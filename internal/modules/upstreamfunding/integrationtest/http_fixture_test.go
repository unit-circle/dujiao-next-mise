package integrationtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/bootstrap/upstreamfunding"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/crypto"
	site "github.com/dujiao-next/internal/modules/siteconnection/application"
	conn "github.com/dujiao-next/internal/modules/siteconnection/domain"
	connections "github.com/dujiao-next/internal/modules/siteconnection/infrastructure/gormstore"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	store "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const supplierAddress = "0x1111111111111111111111111111111111111111"

type fundingMockTransport func(*http.Request) (*http.Response, error)

func (f fundingMockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func replyJSON(v any) (*http.Response, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header)}, nil
}

type fundingHTTPFixture struct {
	id     uint
	path   string
	router *gin.Engine
	store  *store.Store
}

type envelope struct {
	Code    int             `json:"status_code"`
	Message string          `json:"msg"`
	Data    json.RawMessage `json:"data"`
}

func newFundingHTTPFixture(t *testing.T) *fundingHTTPFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "funding.db")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	previousDB, previousTransport := gormdb.DB, http.DefaultTransport
	t.Cleanup(func() {
		gormdb.DB = previousDB
		http.DefaultTransport = previousTransport
		require.NoError(t, pool.Close())
	})
	gormdb.DB = db
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && r.URL.Host == "www.okx.com" && r.URL.RequestURI() == "/api/v5/asset/balances?ccy=USDT" {
			return replyJSON(map[string]any{"code": "0", "data": []map[string]string{{"ccy": "USDT", "availBal": "100"}}})
		}
		return nil, fmt.Errorf("unexpected mock request %s %s", r.Method, r.URL)
	})
	require.NoError(t, db.AutoMigrate(&conn.Connection{}, &d.FundingPolicy{}, &d.FundingOrder{}, &d.BitgetWithdrawal{}, &d.EVMBinding{}, &d.BinanceOrder{}, &d.BitgetPayout{}, &d.AnyshDeposit{}, &d.AnyshTopup{}))
	cfg := &config.Config{}
	cfg.App.SecretKey = "mock-local-test-key"
	token, err := crypto.Encrypt(crypto.DeriveKey(cfg.App.SecretKey), "fake-supplier")
	require.NoError(t, err)
	connectionStore := connections.New(db)
	row := conn.Connection{Protocol: "misebako", BaseURL: gw.SupplierOrigin, ApiSecret: token, Status: "active"}
	require.NoError(t, connectionStore.Create(&row))
	services := &container.Container{Config: cfg, SiteConnectionService: site.NewService(connectionStore, cfg.App.SecretKey, "")}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("admin_id", uint(7)); c.Next() })
	upstreamfunding.Register(router.Group("/admin"), services)
	return &fundingHTTPFixture{id: row.ID, path: fmt.Sprintf("/admin/upstream-funding/%d", row.ID), router: router, store: store.New(db)}
}
func (f *fundingHTTPFixture) request(t *testing.T, method, subpath string, body any) envelope {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}
	request := httptest.NewRequest(method, f.path+subpath, bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Lang", "zh-CN")
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, request)
	var env envelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	return env
}
func (f *fundingHTTPFixture) configure(t *testing.T, auto bool) d.FundingPolicy {
	t.Helper()
	res := f.request(t, http.MethodPut, "", map[string]any{"key": "mock-key", "secret": "mock-secret", "passphrase": "mock-pass", "address": supplierAddress, "enabled": auto, "threshold": "20", "target": "100", "auto_limit": "90"})
	require.Zero(t, res.Code, res.Message)
	p, err := f.store.FundingPolicy(f.id)
	require.NoError(t, err)
	require.NotEmpty(t, p.Secrets)
	require.NotContains(t, p.Secrets, "mock-")
	return p
}
