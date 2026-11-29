package server

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"servify/apps/server/internal/models"
	conversationapp "servify/apps/server/internal/modules/conversation/application"
	emaildelivery "servify/apps/server/internal/modules/email/delivery"
	"servify/apps/server/internal/platform/channel"
	"servify/apps/server/internal/platform/eventbus"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// outboundSeen ring dedup: repeated bus deliveries (redis reconnect rereads etc.) do not send duplicate emails.
type outboundSeen struct {
	mu   sync.Mutex
	ids  map[string]struct{}
	ring []string
	next int
}

func newOutboundSeen(capacity int) *outboundSeen {
	return &outboundSeen{
		ids:  make(map[string]struct{}, capacity),
		ring: make([]string, capacity),
	}
}

func (s *outboundSeen) seenBefore(id string) bool {
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.ids[id]; ok {
		return true
	}
	if old := s.ring[s.next]; old != "" {
		delete(s.ids, old)
	}
	s.ring[s.next] = id
	s.next = (s.next + 1) % len(s.ring)
	s.ids[id] = struct{}{}
	return false
}

// ChannelOutboundDispatcher sends agent replies out via the session's channel: subscribes to
// conversation.message_received; when sender=agent and the session came from the email channel, sends back
// to the visitor's mailbox via the email adapter. AI replies are not sent out this phase (AI first answer is web only, preventing double contact).
//
// The bus handler runs synchronously inside the publisher's goroutine while SMTP delivery can take seconds,
// so real sending goes to a separate goroutine (failures only log; the message main path is not blocked).
// Payload has two paths: the inmemory bus asserts the event object directly; the redis bus only passes
// AggregateID, and the messages table is queried for that session's latest agent reply (same as the webhook).
type ChannelOutboundDispatcher struct {
	db     *gorm.DB
	email  *emaildelivery.Adapter
	logger *logrus.Logger
	seen   *outboundSeen
}

func NewChannelOutboundDispatcher(db *gorm.DB, email *emaildelivery.Adapter, logger *logrus.Logger) *ChannelOutboundDispatcher {
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &ChannelOutboundDispatcher{db: db, email: email, logger: logger, seen: newOutboundSeen(4096)}
}

// Register subscribes to session message events; no-op when db/email are not ready.
func (d *ChannelOutboundDispatcher) Register(bus eventbus.Bus) {
	if bus == nil || d == nil || d.db == nil || d.email == nil {
		return
	}
	bus.Subscribe(conversationapp.ConversationMessageReceivedEventName,
		eventbus.HandlerFunc(func(ctx context.Context, evt eventbus.Event) error {
			d.dispatch(ctx, evt)
			return nil
		}))
}

func (d *ChannelOutboundDispatcher) dispatch(ctx context.Context, evt eventbus.Event) {
	conversationID, msg, ok := d.resolveMessage(evt)
	if !ok || msg.Sender != "agent" || strings.TrimSpace(msg.Content) == "" {
		return
	}
	if d.seen.seenBefore(evt.ID()) {
		return
	}

	var session models.Session
	if err := d.db.WithContext(ctx).First(&session, "id = ?", conversationID).Error; err != nil {
		return // session missing/deleted: no outbound
	}
	if !strings.EqualFold(strings.TrimSpace(session.Platform), "email") {
		return
	}

	var user models.User
	if err := d.db.WithContext(ctx).Select("id", "email").First(&user, session.UserID).Error; err != nil {
		d.logger.WithError(err).Warnf("outbound dispatch: session %s has no owner user", session.ID)
		return
	}
	recipient := strings.TrimSpace(user.Email)
	if recipient == "" {
		d.logger.Warnf("outbound dispatch: user %d has no email, skip outbound for session %s", user.ID, session.ID)
		return
	}

	outbound := channel.OutboundEvent{
		EventID:        evt.ID(),
		Channel:        "email",
		ConversationID: session.ID,
		TargetID:       recipient,
		Kind:           channel.EventKindMessage,
		Payload: map[string]interface{}{
			// Message-ID is not persisted so threading is impossible; the subject is fixed (no reference to prior mail)
			"subject": fmt.Sprintf("New reply in service session #%s", session.ID),
			"text":    msg.Content,
		},
		OccurredAt: msg.CreatedAt,
	}

	// Async send: does not block the synchronous agent-reply path
	go func() {
		sendCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := d.email.Send(sendCtx, outbound); err != nil {
			d.logger.WithError(err).Warnf("outbound dispatch: failed to send email reply for session %s to %s", session.ID, recipient)
		}
	}()
}

// resolveMessage prefers taking the message from the event object (inmemory bus fidelity); the redis bus only
// passes AggregateID, and that session's latest agent message is queried to approximate a restore.
func (d *ChannelOutboundDispatcher) resolveMessage(evt eventbus.Event) (string, conversationapp.ConversationMessageDTO, bool) {
	if convEvt, ok := evt.(conversationapp.ConversationEvent); ok {
		if msg, ok := convEvt.Payload.(conversationapp.ConversationMessageDTO); ok {
			return msg.ConversationID, msg, true
		}
		return "", conversationapp.ConversationMessageDTO{}, false
	}

	conversationID := strings.TrimPrefix(evt.AggregateID(), "conversation:")
	if conversationID == "" || conversationID == evt.AggregateID() {
		return "", conversationapp.ConversationMessageDTO{}, false
	}
	var row models.Message
	if err := d.db.WithContext(context.Background()).
		Where("session_id = ? AND sender = ?", conversationID, "agent").
		Order("created_at DESC, id DESC").
		First(&row).Error; err != nil {
		return "", conversationapp.ConversationMessageDTO{}, false
	}
	return conversationID, conversationapp.ConversationMessageDTO{
		ID:             fmt.Sprintf("%d", row.ID),
		ConversationID: row.SessionID,
		Sender:         row.Sender,
		Kind:           row.Type,
		Content:        row.Content,
		CreatedAt:      row.CreatedAt,
	}, true
}
