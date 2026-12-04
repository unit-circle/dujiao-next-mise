package integrationtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	withdrawhttp "github.com/dujiao-next/internal/modules/wallet/withdrawal/transport/http"
	"github.com/gin-gonic/gin"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWithdrawalCodeExpiryUsesInstantsAcrossTimeZones(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	r := f.apply(t, "request-key-00001", "20")
	if err := f.svc.SendCode(context.Background(), 1, r.ID); err != nil {
		t.Fatal(err)
	}
	expired := f.now.Add(-time.Second).In(time.FixedZone("UTC+8", 8*3600))
	if err := f.db.Model(&domain.Withdrawal{}).Where("id = ?", r.ID).Update("code_expires_at", expired).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Confirm(context.Background(), 1, r.ID, f.mail.codes[1]); !errors.Is(err, contract.ErrCode) {
		t.Fatalf("expired code accepted: %v", err)
	}
	f.assertBalance(t, "100.00", "0.00")
}
func TestWithdrawalEmailFailureNeverFreezesAndSettlementFailureRollsBack(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	r := f.apply(t, "request-key-00001", "20")
	f.mail.fail = true
	if err := f.svc.SendCode(context.Background(), 1, r.ID); !errors.Is(err, contract.ErrMail) {
		t.Fatal(err)
	}
	f.assertBalance(t, "100.00", "0.00")
	f.mail.fail = false
	f.now = f.now.Add(time.Minute)
	f.confirm(t, r)
	if _, err := f.svc.Review(context.Background(), 9, r.ID, contract.ReviewInput{Action: "lock"}); err != nil {
		t.Fatal(err)
	}
	collision := walletdomain.Transaction{UserID: 1, Type: "synthetic", Direction: "settlement", Reference: fmt.Sprintf("withdraw:%d:paid", r.ID), Currency: "CNY"}
	if err := f.db.Create(&collision).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Review(context.Background(), 9, r.ID, contract.ReviewInput{Action: "paid", SourceReviewed: true, PayoutReference: "external-reference"}); err == nil {
		t.Fatal("expected settlement write failure")
	}
	f.assertBalance(t, "80.00", "20.00")
	var saved domain.Withdrawal
	f.db.First(&saved, r.ID)
	if saved.Status != domain.Reviewing {
		t.Fatal("failure committed settlement")
	}
}
func TestLowBalanceRechargeBetweenPollingRunsRearms(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "10", "recharge", "deposit")
	ctx := context.Background()
	f.svc.SetAlertPreference(ctx, 1, true, "20")
	f.svc.CheckLowBalance(ctx, 1)
	f.now = f.now.Add(24 * time.Hour)
	f.credit(t, 1, "40", "recharge", "deposit2")
	if _, _, err := f.wallet.AdminAdjustBalance(walletcontract.AdjustBalanceInput{UserID: 1, OperatorAdminID: 1, Delta: amt("-45"), Currency: "CNY"}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.CheckLowBalance(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if f.mail.alerts != 2 {
		t.Fatal("missed recharge between polling runs")
	}
}
func TestPrivateReceiptHTTPNeverLeaksToOtherOwnerOrAnonymous(t *testing.T) {
	f := setup(t)
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	r, err := f.svc.UploadReceipt(context.Background(), 1, b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	handler := withdrawhttp.New(f.svc)
	for _, tc := range []struct {
		uid  uint
		want int
	}{{0, http.StatusUnauthorized}, {2, http.StatusNotFound}, {1, http.StatusOK}} {
		router := gin.New()
		g := router.Group("/api/v1")
		g.Use(func(c *gin.Context) {
			if tc.uid > 0 {
				c.Set("user_id", tc.uid)
			}
		})
		withdrawhttp.RegisterUserRoutes(g, handler)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/wallet/withdrawal-receipts/%d", r.ID), nil))
		if tc.uid == 1 && rec.Code != http.StatusOK {
			t.Fatalf("owner HTTP status %d", rec.Code)
		}
		if tc.uid != 1 {
			var body struct {
				Status int `json:"status_code"`
			}
			if json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Status != tc.want {
				t.Fatalf("uid=%d business status=%d want=%d", tc.uid, body.Status, tc.want)
			}
		}
		if tc.uid != 1 && bytes.Equal(rec.Body.Bytes(), r.Content) {
			t.Fatal("receipt leaked")
		}
		if tc.uid == 1 && (rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(rec.Body.Bytes(), r.Content)) {
			t.Fatal("private receipt headers or content incorrect")
		}
	}
}
func TestFundingSettledCommissionCountsOnlyAfterWalletTransfer(t *testing.T) {
	l := &ledger{}
	l.add("gift_card_redeem", "in", "40", 0)
	l.check(t, "0.00", nil)
	l.add("affiliate_transfer", "in", "35", 0)
	l.check(t, "35.00", nil)
	l.add("admin_adjust", "in", "50", 0)
	l.check(t, "35.00", nil)
	l.add("order_pay", "out", "10", 1)
	l.check(t, "25.00", nil)
}

func TestWithdrawalWriteThrottleDoesNotConsumeReadBudget(t *testing.T) {
	f := setup(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) { c.Set("user_id", uint(1)) })
	calls := 0
	withdrawhttp.RegisterUserRoutes(group, withdrawhttp.New(f.svc), func(c *gin.Context) {
		calls++
		c.AbortWithStatus(http.StatusTooManyRequests)
	})
	reads, writes := 0, 0
	for _, route := range router.Routes() {
		calls = 0
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(route.Method, strings.ReplaceAll(route.Path, ":id", "1"), nil))
		if route.Method == http.MethodGet {
			reads++
			if calls != 0 {
				t.Fatalf("read consumed write throttle: %s", route.Path)
			}
			continue
		}
		writes++
		if calls != 1 || rec.Code != http.StatusTooManyRequests {
			t.Fatalf("write bypassed throttle: %s %s calls=%d status=%d", route.Method, route.Path, calls, rec.Code)
		}
	}
	if reads != 3 || writes != 6 {
		t.Fatalf("unexpected route coverage: reads=%d writes=%d", reads, writes)
	}
}
