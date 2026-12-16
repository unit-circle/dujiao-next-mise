package smspoolclient

import (
	"context"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"net/url"
	"strconv"
	"strings"
)

var _ contract.CatalogProvider = (*Client)(nil)

func (c *Client) Services(ctx context.Context) ([]contract.SMSService, error) {
	var rows []contract.SMSService
	if err := c.read(ctx, "/service/retrieve_all", nil, false, &rows); err != nil {
		return nil, err
	}
	seen := make(map[int]bool)
	out := make([]contract.SMSService, 0, len(rows))
	for _, s := range rows {
		s.Name = strings.TrimSpace(s.Name)
		if s.ID <= 0 || s.Name == "" || len(s.Name) > 180 || seen[s.ID] || strings.ContainsAny(s.Name, "\r\n") {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, failure("invalid_response", 200)
	}
	return out, nil
}

func (c *Client) ServicePrices(ctx context.Context, id int) ([]contract.NumberPrice, error) {
	type stockRow struct {
		Service int  `json:"service"`
		Country int  `json:"country"`
		Pool    int  `json:"pool"`
		Stock   *int `json:"stock"`
	}
	var batches [][]stockRow
	done := make(chan error, 1)
	go func() {
		done <- c.read(ctx, "/sms/all_stock", url.Values{"service": {strconv.Itoa(id)}}, false, &batches)
	}()
	prices, err := c.pricesFor(ctx, id)
	stockErr := <-done
	if err != nil {
		return nil, err
	}
	// A missing stock snapshot is not a confirmed zero.
	if stockErr != nil {
		return prices, nil
	}
	counts := map[[2]int]*int{}
	for _, batch := range batches {
		for _, r := range batch {
			if r.Service == id && r.Stock != nil && *r.Stock >= 0 && *r.Stock <= 1_000_000_000 {
				counts[[2]int{r.Country, r.Pool}] = r.Stock
			}
		}
	}
	for i, p := range prices {
		prices[i].Stock = counts[[2]int{p.CountryID, p.PoolID}]
	}
	return prices, nil
}

func (c *Client) CountryRate(ctx context.Context, id, country int) (float64, error) {
	var result struct {
		Rate *float64 `json:"success_rate"`
	}
	if err := c.read(ctx, "/request/price", url.Values{"service": {strconv.Itoa(id)}, "country": {strconv.Itoa(country)}}, false, &result); err != nil {
		return 0, err
	}
	if result.Rate == nil || *result.Rate < 0 || *result.Rate > 100 {
		return 0, contract.ErrNotFound
	}
	return *result.Rate, nil
}
