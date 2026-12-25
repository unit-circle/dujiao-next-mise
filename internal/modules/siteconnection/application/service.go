package application

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/logger"
	siteconnectioncontract "github.com/dujiao-next/internal/modules/siteconnection/contract"
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/recharge"
	"github.com/dujiao-next/internal/upstream"

	"github.com/shopspring/decimal"
)

// normalizeCategoryMarkups 清洗前端提交的分类加价：键必须是正整数的上游分类 ID，值必须是非负数，
// 其余条目直接丢弃。结果为空时返回 nil，避免库里留下空对象。
func normalizeCategoryMarkups(input map[string]float64) jsonmap.JSON {
	if len(input) == 0 {
		return nil
	}
	result := make(jsonmap.JSON, len(input))
	for key, percent := range input {
		id, err := strconv.ParseUint(strings.TrimSpace(key), 10, 64)
		if err != nil || id == 0 || percent < 0 {
			continue
		}
		result[strconv.FormatUint(id, 10)] = percent
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// categoryMarkupsEqual 比较两份分类加价是否相同（nil 与空视为相同）。
func categoryMarkupsEqual(a, b jsonmap.JSON) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// MarkupReapplier 在连接定价配置（汇率/加价/取整）变更后，按新配置重算该连接已映射商品的本地售价。
// 由 Catalog Mapping 应用服务实现，通过 setter 注入以避免与本服务的循环依赖。
type MarkupReapplier interface {
	ReapplyMarkup(connectionID uint) (int, error)
	// ReapplyMarkupLocal 只用本地已知数据重算，不访问上游，供保存请求这种必须快速返回的路径使用。
	ReapplyMarkupLocal(connectionID uint) (int, error)
}

// Service 对接连接服务。
type Service struct {
	connRepo        siteconnectioncontract.Repository
	encryptKey      []byte
	uploadsDir      string
	markupReapplier MarkupReapplier
}

// NewService 创建连接服务。
func NewService(connRepo siteconnectioncontract.Repository, appSecretKey, uploadsDir string) *Service {
	return &Service{
		connRepo:   connRepo,
		encryptKey: crypto.DeriveKey(appSecretKey),
		uploadsDir: uploadsDir,
	}
}

// SetMarkupReapplier 注入定价重算器（容器装配时调用）。
func (s *Service) SetMarkupReapplier(r MarkupReapplier) {
	s.markupReapplier = r
}

// Create 创建连接
func (s *Service) Create(input CreateInput) (*siteconnectiondomain.Connection, error) {
	miseRate, err := normalizeMiseCNYRate(input.MiseCNYRate)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Name) == "" || strings.TrimSpace(input.BaseURL) == "" {
		return nil, siteconnectioncontract.ErrInvalid
	}
	if strings.TrimSpace(input.ApiKey) == "" || strings.TrimSpace(input.ApiSecret) == "" {
		return nil, siteconnectioncontract.ErrInvalid
	}

	protocol := strings.TrimSpace(input.Protocol)
	if protocol == "" {
		protocol = constants.ConnectionProtocolDujiaoNext
	}

	if protocol == recharge.Protocol {
		if err := validateRechargeConnection(input.RechargeConfig, input.ApiSecret); err != nil {
			return nil, siteconnectioncontract.ErrInvalid
		}
		var creds recharge.Secrets
		if err := json.Unmarshal([]byte(input.ApiSecret), &creds); err != nil || strings.TrimSpace(creds.CardAPIKey) == "" {
			return nil, siteconnectioncontract.ErrInvalid
		}
	}

	encryptedSecret, err := crypto.Encrypt(s.encryptKey, input.ApiSecret)
	if err != nil {
		return nil, err
	}

	retryMax := input.RetryMax
	if retryMax <= 0 {
		retryMax = 5
	}
	retryIntervals := strings.TrimSpace(input.RetryIntervals)
	if retryIntervals == "" {
		retryIntervals = "[30,60,300]"
	}

	roundingMode := strings.TrimSpace(input.PriceRoundingMode)
	if roundingMode == "" {
		roundingMode = "none"
	}

	conn := &siteconnectiondomain.Connection{
		Name:               strings.TrimSpace(input.Name),
		BaseURL:            strings.TrimRight(strings.TrimSpace(input.BaseURL), "/"),
		ApiKey:             strings.TrimSpace(input.ApiKey),
		ApiSecret:          encryptedSecret,
		Protocol:           protocol,
		CallbackURL:        strings.TrimSpace(input.CallbackURL),
		Status:             constants.ConnectionStatusPending,
		RetryMax:           retryMax,
		RetryIntervals:     retryIntervals,
		ExchangeRate:       s.normalizeExchangeRate(input.ExchangeRate),
		MiseCNYRate:        miseRate,
		PriceMarkupPercent: decimal.NewFromFloat(input.PriceMarkupPercent),
		PriceRoundingMode:  roundingMode,
		CategoryMarkups:    normalizeCategoryMarkups(input.CategoryMarkups),
		RechargeConfig:     input.RechargeConfig,
		AutoSyncPrice:      input.AutoSyncPrice,
	}

	if err := s.connRepo.Create(conn); err != nil {
		return nil, err
	}
	return conn, nil
}

// Update 更新连接
func (s *Service) Update(id uint, input UpdateInput) (*siteconnectiondomain.Connection, error) {
	miseRate, rateErr := normalizeMiseCNYRate(input.MiseCNYRate)
	if rateErr != nil {
		return nil, rateErr
	}
	conn, err := s.connRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, siteconnectioncontract.ErrNotFound
	}

	// 记录定价配置旧值，用于判断本次保存是否需要重算已映射商品的本地售价。
	prevExchangeRate := conn.ExchangeRate
	prevMarkupPercent := conn.PriceMarkupPercent
	prevRoundingMode := conn.PriceRoundingMode
	prevCategoryMarkups := conn.CategoryMarkups

	if strings.TrimSpace(input.Name) != "" {
		conn.Name = strings.TrimSpace(input.Name)
	}
	if strings.TrimSpace(input.BaseURL) != "" {
		conn.BaseURL = strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	}
	if strings.TrimSpace(input.ApiKey) != "" {
		conn.ApiKey = strings.TrimSpace(input.ApiKey)
	}
	if strings.TrimSpace(input.ApiSecret) != "" {
		encrypted, err := crypto.Encrypt(s.encryptKey, input.ApiSecret)
		if err != nil {
			return nil, err
		}
		conn.ApiSecret = encrypted
	}
	if strings.TrimSpace(input.Protocol) != "" {
		conn.Protocol = strings.TrimSpace(input.Protocol)
	}
	if input.RechargeConfig != nil {
		conn.RechargeConfig = input.RechargeConfig
	}
	if conn.Protocol == recharge.Protocol {
		secret, err := s.decryptSecret(conn)
		if err != nil {
			return nil, err
		}
		var credentials recharge.Secrets
		if err := json.Unmarshal([]byte(secret), &credentials); err != nil {
			return nil, siteconnectioncontract.ErrInvalid
		}
		legacyConfig, err := recharge.Parse(conn.RechargeConfig)
		if err != nil {
			return nil, siteconnectioncontract.ErrInvalid
		}
		if strings.TrimSpace(credentials.CardAPIKey) == "" && strings.TrimSpace(legacyConfig.CardAPIKey) != "" {
			credentials.CardAPIKey = strings.TrimSpace(legacyConfig.CardAPIKey)
			secretBytes, err := json.Marshal(credentials)
			if err != nil {
				return nil, err
			}
			encrypted, err := crypto.Encrypt(s.encryptKey, string(secretBytes))
			if err != nil {
				return nil, err
			}
			conn.ApiSecret = encrypted
			cleanConfig := make(map[string]any, len(conn.RechargeConfig))
			for key, value := range conn.RechargeConfig {
				if key != "card_api_key" {
					cleanConfig[key] = value
				}
			}
			conn.RechargeConfig = cleanConfig
			secret = string(secretBytes)
		}
		if err := validateRechargeConnection(conn.RechargeConfig, secret); err != nil {
			return nil, siteconnectioncontract.ErrInvalid
		}
	}
	if input.CallbackURL != "" {
		conn.CallbackURL = strings.TrimSpace(input.CallbackURL)
	}
	if input.RetryMax > 0 {
		conn.RetryMax = input.RetryMax
	}
	if strings.TrimSpace(input.RetryIntervals) != "" {
		conn.RetryIntervals = strings.TrimSpace(input.RetryIntervals)
	}
	if input.ExchangeRate != nil {
		conn.ExchangeRate = s.normalizeExchangeRate(*input.ExchangeRate)
	}
	// Cost FX affects future snapshots only; it must not trigger retail repricing.
	if input.MiseCNYRate != nil {
		conn.MiseCNYRate = miseRate
	}
	if input.PriceMarkupPercent != nil {
		conn.PriceMarkupPercent = decimal.NewFromFloat(*input.PriceMarkupPercent)
	}
	if input.PriceRoundingMode != nil {
		mode := strings.TrimSpace(*input.PriceRoundingMode)
		if mode == "" {
			mode = "none"
		}
		conn.PriceRoundingMode = mode
	}
	if input.CategoryMarkups != nil {
		conn.CategoryMarkups = normalizeCategoryMarkups(input.CategoryMarkups)
	}
	if input.AutoSyncPrice != nil {
		conn.AutoSyncPrice = *input.AutoSyncPrice
	}

	if err := s.connRepo.Update(conn); err != nil {
		return nil, err
	}

	// 定价配置（汇率/加价/取整）发生实际变化时，自动重算该连接已映射商品的本地售价，
	// 避免「改了汇率但已有商品价格不联动」。重算为尽力而为：失败不影响连接保存本身，
	// 仅记录告警，用户仍可通过「重新应用加价」手动补救。
	priceConfigChanged := !conn.ExchangeRate.Equal(prevExchangeRate) ||
		!conn.PriceMarkupPercent.Equal(prevMarkupPercent) ||
		conn.PriceRoundingMode != prevRoundingMode ||
		!categoryMarkupsEqual(conn.CategoryMarkups, prevCategoryMarkups)
	if priceConfigChanged && s.markupReapplier != nil {
		// 保存请求里只能用本地数据重算：完整重算要拉上游全部商品和分类树，
		// 最长可到 5 分钟，会把保存请求拖到反向代理超时、价格只改一半。
		// 需要补齐分类 ID 的场景留给「重新应用加价」按钮。
		if _, err := s.markupReapplier.ReapplyMarkupLocal(conn.ID); err != nil {
			logger.Warnw("reapply_markup_after_connection_update_failed",
				"connection_id", conn.ID, "error", err)
		}
	}

	return conn, nil
}

// Delete 删除连接
func (s *Service) Delete(id uint) error {
	conn, err := s.connRepo.GetByID(id)
	if err != nil {
		return err
	}
	if conn == nil {
		return siteconnectioncontract.ErrNotFound
	}
	return s.connRepo.Delete(id)
}

// GetByID 获取连接
func (s *Service) GetByID(id uint) (*siteconnectiondomain.Connection, error) {
	return s.connRepo.GetByID(id)
}

// List 列表查询
func (s *Service) List(filter siteconnectioncontract.ListFilter) ([]siteconnectiondomain.Connection, int64, error) {
	return s.connRepo.List(filter)
}

// SetStatus 设置连接状态
func (s *Service) SetStatus(id uint, status string) error {
	conn, err := s.connRepo.GetByID(id)
	if err != nil {
		return err
	}
	if conn == nil {
		return siteconnectioncontract.ErrNotFound
	}
	conn.Status = status
	return s.connRepo.Update(conn)
}

// Ping 测试连接
func (s *Service) Ping(id uint) (*PingResult, error) {
	conn, err := s.connRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, siteconnectioncontract.ErrNotFound
	}

	adapter, err := s.GetAdapter(conn)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	result, pingErr := adapter.Ping(ctx)
	now := time.Now()
	conn.LastPingAt = &now
	conn.LastPingOK = pingErr == nil

	if pingErr == nil && conn.Status == constants.ConnectionStatusPending {
		conn.Status = constants.ConnectionStatusActive
	}

	// 更新连接状态（不管 ping 是否成功）
	_ = s.connRepo.Update(conn)

	if pingErr != nil {
		return nil, pingErr
	}
	if result == nil {
		return nil, nil
	}
	return &PingResult{
		SiteName:        result.SiteName,
		ProtocolVersion: result.ProtocolVersion,
		UserID:          result.UserID,
		Balance:         result.Balance,
		Currency:        result.Currency,
		MemberLevel:     result.MemberLevel,
	}, nil
}

func normalizeMiseCNYRate(input *float64) (decimal.Decimal, error) {
	if input == nil {
		return decimal.RequireFromString("6.68"), nil
	}
	if math.IsNaN(*input) || math.IsInf(*input, 0) || *input <= 0 || *input > 1000000 {
		return decimal.Zero, siteconnectioncontract.ErrInvalid
	}
	rate := decimal.NewFromFloat(*input)
	if !rate.Equal(rate.Round(6)) {
		return decimal.Zero, siteconnectioncontract.ErrInvalid
	}
	return rate, nil
}

// GetAdapter 获取连接的适配器（解密 secret 后构建）
func (s *Service) GetAdapter(conn *siteconnectiondomain.Connection) (upstream.Adapter, error) {
	decrypted, err := s.decryptSecret(conn)
	if err != nil {
		return nil, err
	}

	adapterConn := &siteconnectiondomain.Connection{
		ID:             conn.ID,
		BaseURL:        conn.BaseURL,
		ApiKey:         conn.ApiKey,
		ApiSecret:      decrypted,
		Protocol:       conn.Protocol,
		MiseCNYRate:    conn.MiseCNYRate,
		RechargeConfig: conn.RechargeConfig,
	}
	if conn.Protocol == recharge.Protocol {
		return upstream.NewMerchantRechargeAdapter(adapterConn, s.uploadsDir, s.supplierRefs(), s.encryptKey)
	}
	if conn.Protocol == constants.ConnectionProtocolGss {
		return upstream.NewGssSupplierAdapter(adapterConn, s.uploadsDir, s.supplierRefs(), s.encryptKey)
	}
	return upstream.NewAdapter(adapterConn, s.uploadsDir, s.supplierRefs())
}

func (s *Service) decryptSecret(conn *siteconnectiondomain.Connection) (string, error) {
	return crypto.Decrypt(s.encryptKey, conn.ApiSecret)
}

// DecryptSecret 解密加密后的 api_secret（公开方法，用于回调签名验证）
func (s *Service) DecryptSecret(encrypted string) (string, error) {
	return crypto.Decrypt(s.encryptKey, encrypted)
}

// normalizeExchangeRate 规范化汇率值，<=0 时返回 1
func (s *Service) normalizeExchangeRate(rate float64) decimal.Decimal {
	if rate <= 0 {
		return decimal.NewFromInt(1)
	}
	return decimal.NewFromFloat(rate)
}

func (s *Service) supplierRefs() upstream.SupplierRefs {
	refs, _ := s.connRepo.(upstream.SupplierRefs)
	return refs
}

// validateRechargeConnection keeps credential material in the encrypted secret field.
func validateRechargeConnection(config jsonmap.JSON, secret string) error {
	parsed, err := recharge.Parse(config)
	if err != nil {
		return siteconnectioncontract.ErrInvalid
	}
	var credentials recharge.Secrets
	decoder := json.NewDecoder(strings.NewReader(secret))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&credentials); err != nil {
		return siteconnectioncontract.ErrInvalid
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return siteconnectioncontract.ErrInvalid
	}
	cardKey := strings.TrimSpace(credentials.CardAPIKey)
	if cardKey == "" {
		cardKey = strings.TrimSpace(parsed.CardAPIKey) // legacy connections kept this value in recharge_config
	}
	if strings.TrimSpace(credentials.MerchantAPIKey) == "" || cardKey == "" || strings.TrimSpace(credentials.CardSecret) == "" {
		return siteconnectioncontract.ErrInvalid
	}
	return nil
}

// ValidateRechargeConnection validates the separated recharge and card API credentials.
func ValidateRechargeConnection(config jsonmap.JSON, secret string) error {
	return validateRechargeConnection(config, secret)
}
