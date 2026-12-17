package gormstore

import (
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAnyshSharedWallet(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	defer raw.Close()
	require.NoError(t, db.AutoMigrate(&d.AnyshDeposit{}))
	store := New(db)
	now := time.Now().UTC()
	begin := func(conn uint, id, source string) d.AnyshDeposit {
		v := d.AnyshDeposit{ConnectionID: conn, ID: id, StartedAt: now, NextCheck: &now, Source: source, Outcome: "pending"}
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return startDeposit(tx, &v) }))
		return v
	}
	first := begin(1, "first", "okx")
	require.False(t, first.Overlap)
	require.False(t, begin(2, "separate", "bitget").Overlap)
	require.True(t, begin(1, "second", "binance").Overlap)
	first.Outcome = "likely"
	require.ErrorIs(t, store.SaveAnysh(first), ErrFundingConflict)
	current, err := store.AnyshByID(1, "first")
	require.NoError(t, err)
	require.True(t, current.Overlap)
	require.Equal(t, "pending", current.Outcome)
	_, err = store.AnyshByID(2, "first")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	due, err := store.DueAnysh(now)
	require.NoError(t, err)
	require.Len(t, due, 3)
}
