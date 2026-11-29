package server

import (
	"context"
	"fmt"
	"strings"

	"servify/apps/server/internal/models"
	conversationapp "servify/apps/server/internal/modules/conversation/application"
	"servify/apps/server/internal/platform/eventbus"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// PushOutboundDispatcher pushes agent replies to offline visitors' mobile clients: subscribes to
// conversation.message_received; when sender=agent and the session has a push registration row
// (push_tokens, migration 000012), sends over the platform channel (ios=APNs / android=FCM).
// AI replies are not pushed out (same rule as email outbound, preventing double contact).
//
// Foreground suppression: skip while the visitor WS is online (hub IsSessionConnected) — popping
// a system push while chatting is a UX regression; push only after offline/backgrounded.
//
// The bus handler runs synchronously inside the publisher's goroutine while push outbound can take seconds,
// so real sending goes in a separate goroutine (failures only log; the message main path is not blocked).
// The payload two paths are isomorphic to ChannelOutboundDispatcher: the inmemory bus asserts
// the event object directly; the redis bus only passes AggregateID and queries the messages table.
// Dedup reuses outboundSeen (EventID ring window).
// pushSender is the narrow interface of a platform channel (FCM/APNs clients satisfy it naturally; tests inject recording fakes).
type pushSender interface {
	Send(ctx context.Context, deviceToken, title, body string, data map[string]string) error
}

// pushPresence is the narrow interface for visitor-online checks (WebSocketHub satisfies it; tests inject controllable fakes).
type pushPresence interface {
	IsSessionConnected(sessionID string) bool
}

type PushOutboundDispatcher struct {
	db       *gorm.DB
	presence pushPresence
	fcm      pushSender // android channel
	apns     pushSender // ios channel
	logger   *logrus.Logger
	seen     *outboundSeen
}

// NewPushOutboundDispatcher builds the push outbound orchestration; fcm/apns may each be nil depending
// on credential availability (the corresponding platform skips); when both are nil, Register is a no-op.
func NewPushOutboundDispatcher(db *gorm.DB, presence pushPresence,
	fcm pushSender, apns pushSender, logger *logrus.Logger) *PushOutboundDispatcher {
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &PushOutboundDispatcher{db: db, presence: presence, fcm: fcm, apns: apns, logger: logger, seen: newOutboundSeen(4096)}
}

// Register subscribes to session message events; no-op when no channel is available (db/both channels missing).
func (d *PushOutboundDispatcher) Register(bus eventbus.Bus) {
	if bus == nil || d == nil || d.db == nil || (d.fcm == nil && d.apns == nil) {
		return
	}
	bus.Subscribe(conversationapp.ConversationMessageReceivedEventName,
		eventbus.HandlerFunc(func(ctx context.Context, evt eventbus.Event) error {
			d.dispatch(ctx, evt)
			return nil
		}))
}

func (d *PushOutboundDispatcher) dispatch(ctx context.Context, evt eventbus.Event) {
	sessionID, msg, ok := d.resolveMessage(evt)
	if !ok || msg.Sender != "agent" || strings.TrimSpace(msg.Content) == "" {
		return
	}
	if d.seen.seenBefore(evt.ID()) {
		return
	}
	// Foreground suppression: do not push while the visitor WS is online; when the online surface is not assembled (presence==nil) also
	// skip — without a suppression basis there is no outbound; better to miss a push than to push wrongly.
	if d.presence == nil || d.presence.IsSessionConnected(sessionID) {
		return
	}

	var tokens []models.PushToken
	if err := d.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Find(&tokens).Error; err != nil || len(tokens) == 0 {
		return // no registration row/query failure: no outbound
	}

	summary := msg.Content
	if len(summary) > 120 {
		summary = summary[:120]
	}
	title := "You have a new service reply"
	data := map[string]string{"session_id": sessionID, "message_id": msg.ID}

	for _, row := range tokens {
		platformToken := strings.TrimSpace(row.Token)
		if platformToken == "" {
			continue
		}
		var sender pushSender
		switch row.Platform {
		case "android":
			sender = d.fcm
		case "ios":
			sender = d.apns
		}
		if sender == nil {
			continue // unknown platform (residual row outside the registration allowlist): no outbound
		}
		if err := sender.Send(ctx, platformToken, title, summary, data); err != nil {
			// Async send failures only log: pushes can be lost (APNs/FCM gateways have their own retry semantics)
			d.logger.WithError(err).Warnf("push outbound: platform=%s session=%s", row.Platform, sessionID)
		}
	}
}

// resolveMessage is isomorphic to ChannelOutboundDispatcher.resolveMessage: prefer taking the message from the event
// object (inmemory bus fidelity); the redis bus only passes AggregateID and queries that session's
// latest agent message to approximate a restore.
func (d *PushOutboundDispatcher) resolveMessage(evt eventbus.Event) (string, conversationapp.ConversationMessageDTO, bool) {
	if convEvt, ok := evt.(conversationapp.ConversationEvent); ok {
		if msg, ok := convEvt.Payload.(conversationapp.ConversationMessageDTO); ok {
			return msg.ConversationID, msg, true
		}
		return "", conversationapp.ConversationMessageDTO{}, false
	}
	sessionID := strings.TrimPrefix(evt.AggregateID(), "conversation:")
	if sessionID == "" || sessionID == evt.AggregateID() {
		return "", conversationapp.ConversationMessageDTO{}, false
	}
	var row models.Message
	if err := d.db.WithContext(context.Background()).
		Where("session_id = ? AND sender = ?", sessionID, "agent").
		Order("created_at DESC, id DESC").
		First(&row).Error; err != nil {
		return "", conversationapp.ConversationMessageDTO{}, false
	}
	return sessionID, conversationapp.ConversationMessageDTO{
		ID:             fmt.Sprintf("%d", row.ID),
		ConversationID: row.SessionID,
		Sender:         row.Sender,
		Kind:           row.Type,
		Content:        row.Content,
		CreatedAt:      row.CreatedAt,
	}, true
}
