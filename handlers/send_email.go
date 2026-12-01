package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"time"

	"github.com/resend/resend-go/v4"
)

type ResendMailer struct {
	client *resend.Client
	from   string
}

func NewResendMailerFromEnv() (*ResendMailer, error) {
	apiKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	from := strings.TrimSpace(os.Getenv("RESEND_FROM_EMAIL"))
	if from == "" {
		from = strings.TrimSpace(os.Getenv("RESEND_FROM"))
	}
	if apiKey == "" || from == "" {
		return nil, errors.New("RESEND_API_KEY and RESEND_FROM_EMAIL (or RESEND_FROM) are required")
	}
	if _, err := mail.ParseAddress(from); err != nil || strings.ContainsAny(from, "\r\n") {
		return nil, errors.New("Resend sender must be a valid email address")
	}
	client := resend.NewCustomClient(&http.Client{Timeout: 30 * time.Second}, apiKey)
	return &ResendMailer{client: client, from: from}, nil
}

func (m *ResendMailer) SendPasswordResetOTP(toEmail, otp string) error {
	recipient, err := mail.ParseAddress(toEmail)
	if err != nil || recipient.Address != toEmail || strings.ContainsAny(toEmail, "\r\n") {
		return errors.New("invalid reset email recipient")
	}
	response, err := m.client.Emails.Send(&resend.SendEmailRequest{
		From:    m.from,
		To:      []string{toEmail},
		Subject: "Your Password Reset Code",
		Text:    fmt.Sprintf("Your verification code is: %s\nThis code expires in 5 minutes.\nIf you did not request a password reset, please ignore this email.\n", otp),
	})
	if err != nil {
		// Avoid logging provider response bodies, which may contain personal data.
		var apiErr *resend.ResendError
		if errors.As(err, &apiErr) {
			return fmt.Errorf("Resend rejected reset email (HTTP %d)", apiErr.StatusCode)
		}
		var rateErr *resend.RateLimitError
		if errors.As(err, &rateErr) {
			return errors.New("Resend rate limit reached")
		}
		return errors.New("Resend request failed; check network connectivity")
	}
	if response == nil || response.Id == "" {
		return errors.New("Resend response did not contain an email ID")
	}
	return nil
}
