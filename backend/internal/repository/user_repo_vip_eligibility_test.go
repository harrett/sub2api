package repository

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestUserRepositoryGetVIPEligibilitySumsRedeemedBalance(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(`SELECT COALESCE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"total_redeemed_balance"}).AddRow(499.99))

	repo := newUserRepositoryWithSQL(nil, db)
	got, err := repo.GetVIPEligibility(context.Background(), 7)
	require.NoError(t, err)
	require.InDelta(t, 499.99, got.TotalRedeemedBalance, 1e-9)
	require.False(t, got.Eligible)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepositoryGetVIPEligibilityRequiresEitherThreshold(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(`SELECT COALESCE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"total_redeemed_balance"}).AddRow(500))

	repo := newUserRepositoryWithSQL(nil, db)
	got, err := repo.GetVIPEligibility(context.Background(), 7)
	require.NoError(t, err)
	require.True(t, got.Eligible)
	require.NoError(t, mock.ExpectationsWereMet())
}
