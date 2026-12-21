package cardapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestGetCardResponseCorrelation(t *testing.T) {
	for _, id := range []string{"requested", "other", ""} {
		t.Run("response_"+id, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"card":{"card_id":%q,"card_number":"sensitive","cvv":"secret"}}`, id)
			})
			out, err := c.GetCard(context.Background(), "requested")
			if id == "requested" {
				if err != nil || out == nil || out.Card.CardID != id {
					t.Fatalf("matching card rejected: %v", err)
				}
			} else if err == nil || out != nil {
				t.Fatal("unrelated card exposed to caller")
			}
		})
	}
}

func TestGetOperationResponseCorrelation(t *testing.T) {
	for _, id := range []string{"requested", "other", ""} {
		t.Run("response_"+id, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"id":%q,"status":"SUCCESS"}`, id)
			})
			out, err := c.GetOperation(context.Background(), "requested")
			if id == "requested" {
				if err != nil || out == nil || out.ID != id {
					t.Fatalf("matching operation rejected: %v", err)
				}
			} else if err == nil || out != nil {
				t.Fatal("unrelated operation exposed to caller")
			}
		})
	}
}
