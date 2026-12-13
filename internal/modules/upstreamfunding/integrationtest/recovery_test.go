package integrationtest

import (
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestFinishReviewChecksLiveSources(t *testing.T) {
	for _, scenario := range []string{"closed", "open", "credited", "receipt", "amount", "bad_history", "too_many", "auto"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFundingHTTPFixture(t)
			f.configure(t, scenario == "auto")
			row := d.FundingOrder{ID: "12345678901234567890123456789012", Slot: &f.id, ConnectionID: f.id, State: "submitting", Net: "10.30", Fee: "0.0036", SupplierID: "supplier-row", TradeID: "trade", Expires: time.Now().Add(-time.Minute), CreatedAt: time.Now().Add(-11 * time.Minute)}
			if err := f.store.ReserveFunding(&row); err != nil {
				t.Fatal(err)
			}
			upstreamStatus := "WINDOW_CLOSED"
			if scenario == "credited" {
				upstreamStatus = "CREDITED"
			}
			http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" {
					t.Fatal("unexpected write", r.Method, r.URL.Path)
				}
				var result any
				switch r.URL.Path {
				case "/api/v5/asset/withdrawal-history":
					rows := make([]map[string]string, 0)
					if r.URL.Query().Has("clientId") {
						if scenario == "receipt" {
							rows = append(rows, map[string]string{"clientId": row.ID, "wdId": "17", "state": "0"})
						}
					} else {
						if !r.URL.Query().Has("before") {
							t.Fatal("missing time window")
						}
						entry := map[string]string{"ccy": "USDT", "amt": "10.3000", "ts": strconv.FormatInt(time.Now().UnixMilli(), 10)}
						if scenario == "amount" {
							rows = append(rows, entry)
						}
						if scenario == "too_many" {
							entry["amt"] = "50"
							for i := 0; i < 100; i++ {
								rows = append(rows, entry)
							}
						}
						if scenario == "bad_history" {
							return nil, io.ErrUnexpectedEOF
						}
					}
					result = map[string]any{"code": "0", "data": rows}
				case "/pay/check-status/trade":
					status := 3
					if scenario == "open" {
						status = 1
					}
					result = map[string]any{"status_code": 200, "data": map[string]int{"status": status}}
				case "/api/v1/topups":
					result = map[string]any{"items": []map[string]string{{"id": "supplier-row", "status": upstreamStatus}}}
				default:
					t.Fatalf("unexpected review request %s", r.URL)
				}
				return replyJSON(result)
			})
			input := map[string]string{"id": row.ID}
			result := f.request(t, http.MethodPost, "/finish-review", input)
			if scenario == "bad_history" || scenario == "too_many" {
				require.NotZero(t, result.Code)
			} else {
				require.Zero(t, result.Code, result.Message)
			}
			saved, err := f.store.OrderForConnection(f.id, row.ID)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "closed" {
				if saved.State != "review_closed" || saved.Slot != nil {
					t.Fatal(saved.State)
				}
				duplicate := f.request(t, http.MethodPost, "/finish-review", input)
				require.NotZero(t, duplicate.Code, "stale duplicate close accepted")
			} else if saved.State != "submitting" || saved.Slot == nil {
				t.Fatal("released unresolved order")
			}
		})
	}
}
