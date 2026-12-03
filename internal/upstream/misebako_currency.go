package upstream

import (
	"context"
	"errors"
	"time"
)

// Cost FX applies only to new snapshots. Saved quotes keep their original rate.
func (m *MisebakoAdapter) cnyRate(_ context.Context, currency string) (string, time.Time, error) {
	if currency == "CNY" {
		return "1", time.Now().Add(24 * time.Hour), nil
	}
	if currency == "USD" {
		if m.costCNYRate.IsPositive() {
			return m.costCNYRate.String(), time.Now().Add(24 * time.Hour), nil
		}
		return "6.68", time.Now().Add(24 * time.Hour), nil
	}
	return "", time.Time{}, errors.New("unsupported direct quote settlement currency")
}
