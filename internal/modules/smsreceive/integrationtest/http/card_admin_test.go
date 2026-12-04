package http_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/app/httpserver/middleware"
	"github.com/dujiao-next/internal/authz"
	appcrypto "github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/modules/smsreceive/application"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	smsreceivehttp "github.com/dujiao-next/internal/modules/smsreceive/transport/http"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func adminCardsHTTP(t *testing.T, role string, authenticated bool, orderID uint) (*gin.Engine, *gormstore.Store, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cards-http.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(domain.MigrationModels()...); err != nil {
		t.Fatal(err)
	}
	code, secret := "SMS-11223344-55667788-99AABBCC-DDEEFF0011223344", "http-only-test-key"
	enc, err := appcrypto.Encrypt(appcrypto.DeriveKey(secret), code)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(code))
	store := gormstore.New(db)
	if err = store.CreateCard(&domain.Card{ID: 1, CodeHash: hex.EncodeToString(hash[:]), CodeEncrypted: enc, CodeMasked: "SMS-1122…3344", Uses: 5, Status: "active", OrderID: orderID}); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveAllocation(&domain.Allocation{Reference: "card:1", Uses: 5, State: "committed"}); err != nil {
		t.Fatal(err)
	}
	access, err := authz.NewService(db)
	if err != nil {
		t.Fatal(err)
	}
	if err = access.BootstrapBuiltinRoles(); err != nil {
		t.Fatal(err)
	}
	if err = access.SetAdminRoles(42, []string{role}); err != nil {
		t.Fatal(err)
	}
	service := application.NewService(application.Options{Store: store, AppSecretKey: secret, ProviderFactory: func(string) contract.Provider {
		t.Fatal("card management must never call a provider")
		return nil
	}})
	engine := gin.New()
	admin := engine.Group("/api/v1/admin")
	if authenticated {
		admin.Use(func(c *gin.Context) { c.Set("admin_id", uint(42)); c.Next() })
	}
	admin.Use(middleware.AdminRBACMiddleware(access))
	smsreceivehttp.NewHandler(service).RegisterAdmin(admin)
	return engine, store, code
}

func TestAdminCardsDedicatedPermissionsAndNoSecretDisclosure(t *testing.T) {
	for _, role := range []string{"operations", "readonly_auditor", "support", "finance", "system_admin"} {
		for _, authenticated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/auth=%t", role, authenticated), func(t *testing.T) {
				engine, store, code := adminCardsHTTP(t, role, authenticated, 0)
				for _, action := range []string{"reveal", "void"} {
					w := httptest.NewRecorder()
					req := httptest.NewRequest("POST", "/api/v1/admin/sms-receive/cards/1/"+action+"?admin_id=999", strings.NewReader(`{"admin_id":999,"user_id":999}`))
					req.Header.Set("Content-Type", "application/json")
					engine.ServeHTTP(w, req)
					var result struct {
						Status int `json:"status_code"`
						Data   struct {
							Code       string `json:"code"`
							Status     string `json:"status"`
							VoidedUses int    `json:"voided_uses"`
						} `json:"data"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
						t.Fatal(err)
					}
					if role == "operations" && authenticated {
						if result.Status != 0 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
							t.Fatalf("authorized action failed: code=%d cache=%q", result.Status, w.Header().Get("Cache-Control"))
						}
						if action == "reveal" && result.Data.Code != code {
							t.Fatal("wrong original code")
						}
						if action == "void" && (result.Data.Status != "disabled" || result.Data.VoidedUses != 5 || result.Data.Code != "") {
							t.Fatal("void response differs or disclosed code")
						}
					} else if result.Status == 0 || strings.Contains(w.Body.String(), code) {
						t.Fatal("restricted role received a sensitive action")
					}
				}
				logs, _, err := store.ListLogs(contract.ListFilter{PageSize: 100})
				if err != nil {
					t.Fatal(err)
				}
				want := 0
				if role == "operations" && authenticated {
					want = 2
				}
				if len(logs) != want {
					t.Fatalf("audit count=%d want=%d", len(logs), want)
				}
				for _, log := range logs {
					if log.AdminID != 42 || log.UserID != 0 || log.CardID != 1 {
						t.Fatal("request spoofed audit identity")
					}
				}
				encoded, _ := json.Marshal(logs)
				if strings.Contains(string(encoded), code) {
					t.Fatal("original card stored in audit")
				}
			})
		}
	}
}

func TestAdminCardHTTPRejectsGETInvalidIDAndPurchasedVoid(t *testing.T) {
	engine, store, code := adminCardsHTTP(t, "operations", true, 74)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/sms-receive/cards/1/reveal"},
		{"GET", "/api/v1/admin/sms-receive/cards/1/void"},
		{"POST", "/api/v1/admin/sms-receive/cards/0/reveal"},
		{"POST", "/api/v1/admin/sms-receive/cards/4294967296/reveal"},
		{"POST", "/api/v1/admin/sms-receive/cards/99999/reveal"},
		{"POST", "/api/v1/admin/sms-receive/cards/1/void"},
	} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if tc.method == "GET" {
			if w.Code != 404 {
				t.Fatalf("GET performed sensitive action: %d", w.Code)
			}
		} else {
			var payload struct {
				Status int `json:"status_code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || payload.Status == 0 {
				t.Fatalf("invalid mutation succeeded: path=%s err=%v", tc.path, err)
			}
			if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("sensitive failure is cacheable")
			}
		}
		if strings.Contains(w.Body.String(), code) {
			t.Fatal("invalid request leaked code")
		}
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/admin/sms-receive/cards", nil))
	if strings.Contains(w.Body.String(), code) || !strings.Contains(w.Body.String(), `"void_reason":"order_requires_aftersales"`) {
		t.Fatal("list leaked plaintext or offered direct void for a purchased card")
	}
	c, _ := store.Card(1, false)
	if c.Status != "active" || c.VoidedUses != 0 {
		t.Fatal("purchased card mutated")
	}
}
