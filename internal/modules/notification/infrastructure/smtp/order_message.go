package smtp

import (
	"bytes"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"

	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"github.com/dujiao-next/internal/telegramidentity"
)

func (s *Service) sendOrderStatusEmail(toEmail string, input notificationcontract.OrderStatusEmailInput, locale, subject, body string, setting *settingsmessaging.OrderEmailTemplateSetting) error {
	if telegramidentity.IsPlaceholderEmail(toEmail) {
		return nil
	}
	from, addr, err := s.prepareSMTPEnvelope(toEmail, input.MailBrand.FromName)
	if err != nil {
		return err
	}
	htmlBody, err := buildOrderStatusHTMLForTemplate(input, locale, subject, body, setting)
	if err != nil {
		return err
	}
	message, err := buildOrderEmailMessage(from, toEmail, subject, body, htmlBody, input, locale)
	if err != nil {
		return err
	}
	return s.sendSMTPMessage(addr, toEmail, []byte(message))
}

func buildOrderEmailMessage(from, to, subject, plainBody, htmlBody string, input notificationcontract.OrderStatusEmailInput, locale string) (string, error) {
	plainBody = buildOrderPlainBody(input, locale, plainBody)
	if input.AttachmentName == "" || input.AttachmentContent == "" {
		return buildAlternativeEmailMessage(from, to, subject, plainBody, htmlBody, input.MailBrand.ReplyTo)
	}
	alternativeBody, alternativeBoundary, err := buildAlternativeEmailBody(plainBody, htmlBody)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Type", mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": alternativeBoundary}))
	part, err := writer.CreatePart(header)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(alternativeBody); err != nil {
		return "", err
	}
	header = textproto.MIMEHeader{}
	header.Set("Content-Type", "text/plain; charset=UTF-8")
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": input.AttachmentName}))
	header.Set("Content-Transfer-Encoding", "quoted-printable")
	part, err = writer.CreatePart(header)
	if err != nil {
		return "", err
	}
	encoded := quotedprintable.NewWriter(part)
	if _, err := encoded.Write([]byte(input.AttachmentContent)); err != nil {
		return "", err
	}
	if err := encoded.Close(); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	var message bytes.Buffer
	writeStandardHeaders(&message, from, to, subject, input.MailBrand.ReplyTo)
	fmt.Fprintf(&message, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", writer.Boundary())
	message.Write(body.Bytes())
	return message.String(), nil
}
