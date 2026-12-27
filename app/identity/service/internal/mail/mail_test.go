package mail

import (
	"context"
	"errors"
	"strings"
	"testing"

	mailpb "github.com/Servora-Kit/servora/api/go/servora/infra/mail/v1"
	"google.golang.org/protobuf/proto"
)

type fakeSender struct {
	message Message
	err     error
}

func (sender *fakeSender) Send(_ context.Context, message Message) error {
	sender.message = message
	return sender.err
}

func TestMailerRendersVerificationAndPasswordReset(t *testing.T) {
	templates, err := NewTemplates()
	if err != nil {
		t.Fatalf("NewTemplates() error = %v", err)
	}
	sender := new(fakeSender)
	mailer, err := NewMailer(sender, From{Address: "no-reply@framework.local", Name: "Plateau Account Center"}, templates)
	if err != nil {
		t.Fatalf("NewMailer() error = %v", err)
	}

	if err := mailer.SendVerification(t.Context(), "person@example.com", "https://id.example/verify#token", 24); err != nil {
		t.Fatalf("SendVerification() error = %v", err)
	}
	if sender.message.Subject != "验证您的邮箱 - Plateau Account Center" || sender.message.To != "person@example.com" {
		t.Fatalf("verification message = %#v", sender.message)
	}
	verificationHTML := string(sender.message.HTML)
	if !strings.Contains(verificationHTML, "https://id.example/verify#token") || !strings.Contains(verificationHTML, "data:image/png;base64,") || !strings.Contains(verificationHTML, "Plateau Account Center") {
		t.Fatal("verification message omitted link, brand, or embedded logo")
	}

	if err := mailer.SendPasswordReset(t.Context(), "person@example.com", "https://id.example/reset#token", 1); err != nil {
		t.Fatalf("SendPasswordReset() error = %v", err)
	}
	if sender.message.Subject != "重置您的密码 - Plateau Account Center" || !strings.Contains(string(sender.message.HTML), "https://id.example/reset#token") || !strings.Contains(string(sender.message.HTML), "Plateau Account Center") {
		t.Fatalf("password reset message = %#v", sender.message)
	}
}

func TestMailerPropagatesSynchronousSenderFailure(t *testing.T) {
	templates, err := NewTemplates()
	if err != nil {
		t.Fatalf("NewTemplates() error = %v", err)
	}
	sendErr := errors.New("SMTP unavailable")
	mailer, err := NewMailer(&fakeSender{err: sendErr}, From{Address: "no-reply@framework.local"}, templates)
	if err != nil {
		t.Fatalf("NewMailer() error = %v", err)
	}
	if err := mailer.SendVerification(t.Context(), "person@example.com", "https://id.example/verify#token", 24); !errors.Is(err, sendErr) {
		t.Fatalf("SendVerification() error = %v, want SMTP error", err)
	}
}

func TestMailConfigurationIsRequired(t *testing.T) {
	if _, err := NewSender(nil); err == nil {
		t.Fatal("NewSender(nil) error = nil")
	}
	if _, err := NewSender(&mailpb.Mail{}); err == nil {
		t.Fatal("缺失 SMTP 配置未被拒绝")
	}
	if _, err := NewFrom(nil); err == nil {
		t.Fatal("NewFrom(nil) error = nil")
	}
	config := &mailpb.Mail{
		Smtp: &mailpb.SMTP{Host: "localhost"},
		From: &mailpb.MailFrom{Address: "no-reply@framework.local", Name: "Plateau Account Center"},
	}
	if _, err := NewSender(config); err != nil {
		t.Fatalf("NewSender(valid) error = %v", err)
	}
	if config.GetSmtp().GetPort() != 587 {
		t.Fatalf("SMTP 默认端口 = %d，期望 587", config.GetSmtp().GetPort())
	}
	if _, err := NewSender(&mailpb.Mail{Smtp: &mailpb.SMTP{Host: "localhost", Port: proto.Int32(0)}}); err == nil {
		t.Fatal("显式 SMTP 端口 0 未被拒绝")
	}
	if from, err := NewFrom(config); err != nil || from.Address != "no-reply@framework.local" {
		t.Fatalf("NewFrom(valid) = %#v, %v", from, err)
	}
}
