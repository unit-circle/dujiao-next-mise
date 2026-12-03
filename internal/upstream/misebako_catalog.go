package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/shopspring/decimal"
)

type miseCatalog struct {
	Currency   string `json:"currency"`
	Categories []struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"categories"`
	Items []miseOffer `json:"items"`
}
type miseOffer struct {
	QuoteFields      json.RawMessage `json:"quoteFields"`
	ID               string          `json:"id"`
	Title            string          `json:"title"`
	Description      string          `json:"description"`
	CategorySlug     string          `json:"categorySlug"`
	PricingMode      string          `json:"pricingMode"`
	FulfillmentMode  string          `json:"fulfillmentMode"`
	UnitMinor        *string         `json:"unitMinor"`
	Stock            *int            `json:"stock"`
	AllowBackorder   bool            `json:"allowBackorder"`
	PriceUnavailable bool            `json:"priceUnavailable"`
	Product          *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"product"`
	Capabilities struct {
		QuoteEndpoint string `json:"quoteEndpoint"`
		MinQuantity   int    `json:"minQuantity"`
		MaxQuantity   int    `json:"maxQuantity"`
	} `json:"capabilities"`
	Images []struct {
		URL string `json:"url"`
	} `json:"images"`
}

func (m *MisebakoAdapter) catalog(ctx context.Context) (*miseCatalog, error) {
	var c miseCatalog
	if err := m.request(ctx, http.MethodGet, "/catalog?locale=zh-CN", "", nil, &c); err != nil {
		return nil, err
	}
	if c.Currency == "" {
		return nil, errors.New("Misebako catalog currency is missing")
	}
	return &c, nil
}

func (m *MisebakoAdapter) ListCategories(ctx context.Context) (*CategoryListResult, error) {
	c, err := m.catalog(ctx)
	if err != nil {
		return nil, err
	}
	result := &CategoryListResult{Supported: true, Categories: []UpstreamCategory{}}
	for _, category := range c.Categories {
		id, err := m.reference("category", category.Slug)
		if err != nil {
			return nil, err
		}
		result.Categories = append(result.Categories, UpstreamCategory{ID: id, Slug: category.Slug, Name: jsonmap.JSON{"zh-CN": category.Name}})
	}
	return result, nil
}

func (m *MisebakoAdapter) products(ctx context.Context) ([]UpstreamProduct, error) {
	c, err := m.catalog(ctx)
	if err != nil {
		return nil, err
	}
	products := []UpstreamProduct{}
	rateText, _, err := m.cnyRate(ctx, c.Currency)
	if err != nil {
		return nil, err
	}
	rate, err := decimal.NewFromString(rateText)
	if err != nil {
		return nil, err
	}
	indices := map[string]int{}
	for _, offer := range c.Items {
		// Input-priced offers require a buyer-bound quote, never a zero-price cart item.
		if offer.PricingMode != "FIXED" || offer.UnitMinor == nil || offer.PriceUnavailable || offer.Capabilities.QuoteEndpoint != "/quotes" {
			continue
		}
		amount, err := miseAmount(*offer.UnitMinor, c.Currency)
		if err != nil {
			return nil, err
		}
		nativeAmount, _ := decimal.NewFromString(amount)
		amount = nativeAmount.Mul(rate).Round(2).StringFixed(2)
		key, title := offer.ID, offer.Title
		if offer.Product != nil && offer.Product.ID != "" {
			key = offer.Product.ID
			if offer.Product.Name != "" {
				title = offer.Product.Name
			}
		}
		index, exists := indices[key]
		if !exists {
			id, err := m.reference("product", key)
			if err != nil {
				return nil, err
			}
			var categoryID uint
			if offer.CategorySlug != "" {
				categoryID, err = m.reference("category", offer.CategorySlug)
				if err != nil {
					return nil, err
				}
			}
			p := UpstreamProduct{ID: id, Slug: key, Title: jsonmap.JSON{"zh-CN": title}, Description: jsonmap.JSON{"zh-CN": offer.Description}, Content: jsonmap.JSON{"zh-CN": offer.Description}, Currency: "CNY", PriceAmount: amount, FulfillmentType: "auto", IsActive: true, CategoryID: categoryID, Images: []string{}, SKUs: []UpstreamSKU{}}
			for _, img := range offer.Images {
				p.Images = append(p.Images, img.URL)
			}
			index = len(products)
			indices[key] = index
			products = append(products, p)
		}
		id, err := m.reference("sku", offer.ID)
		if err != nil {
			return nil, err
		}
		stock, status := -1, "unlimited"
		if offer.Stock != nil {
			stock = *offer.Stock
			status = "in_stock"
			if stock <= 0 {
				status = "out_of_stock"
			}
		}
		if offer.AllowBackorder {
			stock = -1
			status = "unlimited"
		}
		products[index].SKUs = append(products[index].SKUs, UpstreamSKU{ID: id, SKUCode: offer.ID, SpecValues: jsonmap.JSON{"zh-CN": offer.Title}, PriceAmount: amount, StockQuantity: stock, StockStatus: status, IsActive: true})
		current, _ := decimal.NewFromString(products[index].PriceAmount)
		candidate, _ := decimal.NewFromString(amount)
		if candidate.LessThan(current) {
			products[index].PriceAmount = amount
		}
	}
	sort.Slice(products, func(i, j int) bool { return products[i].ID < products[j].ID })
	return products, nil
}

func (m *MisebakoAdapter) ListProducts(ctx context.Context, opts ListProductsOpts) (*ProductListResult, error) {
	products, err := m.products(ctx)
	if err != nil {
		return nil, err
	}
	page, size := opts.Page, opts.PageSize
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	start := len(products)
	if page <= (len(products)+size-1)/size {
		start = (page - 1) * size
	}
	end := min(start+size, len(products))
	return &ProductListResult{Total: len(products), Items: products[start:end], Page: page, PageSize: size, IncludesInactive: false}, nil
}

func (m *MisebakoAdapter) GetProduct(ctx context.Context, id uint) (*UpstreamProduct, error) {
	products, err := m.products(ctx)
	if err != nil {
		return nil, err
	}
	for i := range products {
		if products[i].ID == id {
			return &products[i], nil
		}
	}
	return nil, ErrUpstreamProductUnavailable
}
