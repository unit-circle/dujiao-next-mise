package application

import (
	"github.com/dujiao-next/internal/modules/procurement/application/directclosure"
	"github.com/dujiao-next/internal/modules/procurement/application/supplierrefund"
	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
)

type Options struct {
	RefundDirect       func(uint, string) error
	NeedsReview        func(error) bool
	DirectOrders       procurementcontract.DirectOrderReader
	Repository         procurementcontract.Repository
	Orders             procurementcontract.OrderRepository
	ProductMappings    procurementcontract.ProductMappingReader
	SKUMappings        procurementcontract.SKUMappingReader
	Connections        procurementcontract.ConnectionProvider
	Queue              procurementcontract.Enqueuer
	OrderLifecycle     procurementcontract.OrderLifecycle
	DownstreamCallback procurementcontract.DownstreamCallbackEnqueuer
	BotNotifier        procurementcontract.BotFulfillmentNotifier
	Notifications      procurementcontract.FailureNotifier
}

type Service struct {
	closures directclosure.Service
	*supplierrefund.SupplierRefundService
	directOrders       procurementcontract.DirectOrderReader
	procRepo           procurementcontract.Repository
	orderRepo          procurementcontract.OrderRepository
	mappingRepo        procurementcontract.ProductMappingReader
	skuMapRepo         procurementcontract.SKUMappingReader
	connections        procurementcontract.ConnectionProvider
	queue              procurementcontract.Enqueuer
	orderLifecycle     procurementcontract.OrderLifecycle
	downstreamCallback procurementcontract.DownstreamCallbackEnqueuer
	botNotifier        procurementcontract.BotFulfillmentNotifier
	notifications      procurementcontract.FailureNotifier
}

var _ procurementcontract.UseCase = (*Service)(nil)

func NewService(options Options) *Service {
	s := &Service{
		SupplierRefundService: supplierrefund.New(options.Repository, options.Orders, options.Connections),
		directOrders:          options.DirectOrders,
		procRepo:              options.Repository, orderRepo: options.Orders,
		mappingRepo: options.ProductMappings, skuMapRepo: options.SKUMappings,
		connections: options.Connections, queue: options.Queue,
		orderLifecycle: options.OrderLifecycle, downstreamCallback: options.DownstreamCallback,
		botNotifier: options.BotNotifier, notifications: options.Notifications,
	}
	s.closures = directclosure.Service{
		DirectOrders: options.DirectOrders, Repository: options.Repository, Connections: options.Connections,
		OrderLifecycle: options.OrderLifecycle, DownstreamCallback: options.DownstreamCallback,
		RefundDirect: options.RefundDirect, NeedsReview: options.NeedsReview, NotifyFailure: s.notifyProcurementFailure,
	}
	return s
}
