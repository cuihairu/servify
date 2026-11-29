package server

import (
	"context"

	emailinfra "servify/apps/server/internal/modules/email/infra"
	satisfapp "servify/apps/server/internal/modules/satisfaction/application"
)

// surveyEmailMailer adapts the email channel's SMTP sender to the satisfaction module's
// SurveyMailer narrow interface (plain-text RFC 5322 message, reusing ComposeTextMessage encoding).
type surveyEmailMailer struct {
	sender emailinfra.SMTPSender
	from   string
}

var _ satisfapp.SurveyMailer = (*surveyEmailMailer)(nil)

func (m *surveyEmailMailer) SendSurveyEmail(ctx context.Context, to, subject, textBody string) error {
	msg, err := emailinfra.ComposeTextMessage(m.from, to, subject, textBody, "")
	if err != nil {
		return err
	}
	return m.sender.Send(ctx, m.from, []string{to}, msg)
}
