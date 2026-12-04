package http_test

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/modules/smsreceive/application"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	smsreceivehttp "github.com/dujiao-next/internal/modules/smsreceive/transport/http"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestUserLeaseReadIsAuthorizedAndDoesNotCallProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "http.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	defer sqlDB.Close()
	if err = db.AutoMigrate(domain.MigrationModels()...); err != nil {
		t.Fatal(err)
	}
	store := gormstore.New(db)
	if err = store.CreateLease(&domain.Lease{ID: "owned-lease", UserID: 7, RequestKey: "request-1", Phone: "15550000001", PhoneReady: true, SMSCode: "123456", Status: "received", AccountingState: "charged", ProviderJobID: func() *string { v := "private-provider-job"; return &v }()}); err != nil {
		t.Fatal(err)
	}
	service := application.NewService(application.Options{Store: store, AppSecretKey: "test-only-key", ProviderFactory: func(string) contract.Provider { t.Fatal("GET constructed a provider"); return nil }})
	h := smsreceivehttp.NewHandler(service)
	for _, test := range []struct {
		name          string
		user          uint
		authenticated bool
		wantCode      int
	}{{"own", 7, true, 0}, {"foreign", 8, true, response.CodeNotFound}, {"anonymous", 0, false, response.CodeUnauthorized}} {
		t.Run(test.name, func(t *testing.T) {
			engine := gin.New()
			g := engine.Group("/api/v1")
			if test.authenticated {
				g.Use(func(c *gin.Context) { c.Set("user_id", test.user); c.Next() })
			}
			h.RegisterUser(g)
			request := httptest.NewRequest("GET", "/api/v1/sms-receive/leases/owned-lease?user_id=7", nil)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, request)
			var payload struct {
				StatusCode int `json:"status_code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.StatusCode != test.wantCode {
				t.Fatalf("response=%s", w.Body.String())
			}
			if strings.Contains(w.Body.String(), "private-provider-job") || strings.Contains(w.Body.String(), "request-1") {
				t.Fatal("internal provider identifiers leaked")
			}
			if test.wantCode != 0 && strings.Contains(w.Body.String(), "123456") {
				t.Fatal("SMS leaked to non-owner")
			}
		})
	}
}
