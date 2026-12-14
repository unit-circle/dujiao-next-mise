package directquote

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"
)

const (
	ticketPrefix = "v1."
	ticketTTL    = 15 * time.Minute
)

// A signature protects the price snapshot from modification but does not hide
// it or the supplier request ID. Seal the signed quote before it leaves the API.
func (s *DirectQuoteService) ticketCipher() (cipher.AEAD, error) {
	key := hmac.New(sha256.New, s.secret)
	key.Write([]byte("dujiao/direct-quote/ticket/v1"))
	block, err := aes.NewCipher(key.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *DirectQuoteService) sealTicket(signed string) (string, error) {
	aead, err := s.ticketCipher()
	if err != nil {
		return "", err
	}
	sealed := aead.Seal(nil, nil, []byte(signed), []byte(ticketPrefix))
	return ticketPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *DirectQuoteService) openTicket(ticket string) (string, error) {
	body, ok := strings.CutPrefix(ticket, ticketPrefix)
	if !ok {
		return "", ErrDirectQuote
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil {
		return "", ErrDirectQuote
	}
	aead, err := s.ticketCipher()
	if err != nil {
		return "", err
	}
	signed, err := aead.Open(nil, nil, sealed, []byte(ticketPrefix))
	if err != nil {
		return "", ErrDirectQuote
	}
	return string(signed), nil
}
