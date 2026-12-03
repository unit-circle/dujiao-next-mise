package directquote

import (
	"context"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	"regexp"
	"strings"
)

var directOrderPattern = regexp.MustCompile(`^MQ[0-9a-f]{32}$`)
var directInputPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func (s *DirectQuoteService) Delivery(ctx context.Context, userID uint, orderNo string) (*ordercontract.DirectDelivery, error) {
	if userID == 0 || !directOrderPattern.MatchString(orderNo) {
		return nil, ErrDirectQuote
	}
	gateway, ok := s.gateway.(ordercontract.DirectOrderGateway)
	if !ok {
		return nil, ErrDirectQuote
	}
	return gateway.Delivery(ctx, userID, orderNo)
}
func (s *DirectQuoteService) UpdateInput(ctx context.Context, userID uint, orderNo, field, value string, consent bool) (*ordercontract.DirectDelivery, error) {
	if userID == 0 || !consent || !directOrderPattern.MatchString(orderNo) || !directInputPattern.MatchString(field) || strings.TrimSpace(value) == "" || len(value) > 131072 {
		return nil, ErrDirectQuote
	}
	gateway, ok := s.gateway.(ordercontract.DirectOrderGateway)
	if !ok {
		return nil, ErrDirectQuote
	}
	return gateway.UpdateInput(ctx, userID, orderNo, field, value)
}
