package contract

import (
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"time"
)

type Store interface {
	WithinTransaction(func(Store) error) error
	Settings() (*domain.Settings, error)
	SaveSettings(*domain.Settings) error
	Offer(uint, uint) (*domain.Offer, error)
	SaveOffer(*domain.Offer) error
	Offers() ([]domain.Offer, error)
	LockUser(uint) error
	Grants(uint, bool) ([]domain.Grant, error)
	Grant(uint, bool) (*domain.Grant, error)
	GrantBySource(string, bool) (*domain.Grant, error)
	CreateGrant(*domain.Grant) error
	SaveGrant(*domain.Grant) error
	Delivery(uint, bool) (*domain.Delivery, error)
	CreateDelivery(*domain.Delivery) error
	SaveDelivery(*domain.Delivery) error
	CardByHash(string, bool) (*domain.Card, error)
	CardsByOrder(uint, bool) ([]domain.Card, error)
	CreateCard(*domain.Card) error
	SaveCard(*domain.Card) error
	ListCards(ListFilter) ([]domain.Card, int64, error)
	Lease(string, uint, bool) (*domain.Lease, error)
	LeaseByRequest(string) (*domain.Lease, error)
	CreateLease(*domain.Lease) error
	SaveLease(*domain.Lease) error
	ListLeases(ListFilter) ([]domain.Lease, int64, error)
	DueLeases(time.Time, int) ([]domain.Lease, error)
	HasUnsettledLeases() (bool, error)
	HasUnsettledOrder(uint) (bool, error)
	HasUnsettledGrant(uint) (bool, error)
	Operation(string, bool) (*domain.Operation, error)
	OperationByRequest(string) (*domain.Operation, error)
	CreateOperation(*domain.Operation) error
	SaveOperation(*domain.Operation) error
	CreateLog(*domain.Log) error
	ListLogs(ListFilter) ([]domain.Log, int64, error)
	Capacity(bool) (*domain.Capacity, error)
	SaveCapacity(*domain.Capacity) error
	Allocation(string, bool) (*domain.Allocation, error)
	SaveAllocation(*domain.Allocation) error
	AllocationTotals() (held, committed int, err error)
	AllGrants() ([]domain.Grant, error)
	AllCards() ([]domain.Card, error)
	AllDeliveries() ([]domain.Delivery, error)
	GrantsByOrder(uint, bool) ([]domain.Grant, error)
	Card(uint, bool) (*domain.Card, error)
	RefundReservation(string, bool) (*domain.RefundReservation, error)
	RefundReservations(uint) ([]domain.RefundReservation, error)
	SaveRefundReservation(*domain.RefundReservation) error
	RefundParts(uint) ([]domain.RefundPart, error)
	CreateRefundPart(*domain.RefundPart) error
	ReserveOrder(CapacityOrder) error
	ReleaseOrder(uint) error
	CommitOrder(uint) error
	HoldAllocation(*domain.Allocation, time.Time) error
}
