package merchantapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestQueryOrderResponseCorrelation(t *testing.T) {
	for _, id := range []string{"requested", "another", ""} {
		t.Run("response_"+id, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"code":0,"data":{"order_no":%q,"status":"success"}}`, id)
			})
			out, err := c.QueryOrder(context.Background(), "requested")
			if id == "requested" {
				if err != nil || out == nil || out.OrderNo != id {
					t.Fatalf("matching response rejected: %v", err)
				}
			} else if err == nil || out != nil {
				t.Fatal("unrelated response exposed to caller")
			}
		})
	}
}

func TestQueryOrdersResponseCorrelation(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		wantCount  int
		wantError  bool
	}{
		{"duplicates_and_skipped", `[{"order_no":"a"},{"order_no":"a"}]`, 2, false},
		{"all_missing", `[]`, 0, false},
		{"unrequested", `[{"order_no":"a"},{"order_no":"other"}]`, 0, true},
		{"missing_id", `[{"order_no":"a"},{}]`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"code":0,"data":%s}`, tc.data)
			})
			out, err := c.QueryOrders(context.Background(), []string{"a", "missing", "a"})
			if (err != nil) != tc.wantError || len(out) != tc.wantCount {
				t.Fatalf("got count=%d error=%v", len(out), err)
			}
			if tc.wantError && out != nil {
				t.Fatal("partial unvalidated results exposed")
			}
		})
	}
}
