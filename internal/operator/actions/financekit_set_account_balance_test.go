package actions

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

func TestFinanceKitSetAccountBalance_LiabilityBookedOnlyAndSign(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		snapshot    *FinanceKitBalanceSnapshot
		wantUpdated bool
		wantBalance string
	}{
		{
			name: "debit booked is positive owed",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("900.00"), IsCredit: false, AsOf: t0},
				Booked:    &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("100.00"), IsCredit: false, AsOf: t0},
			},
			wantUpdated: true,
			wantBalance: "100.00",
		},
		{
			name: "credit booked is negative owed",
			snapshot: &FinanceKitBalanceSnapshot{
				Booked: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("25.50"), IsCredit: true, AsOf: t0},
			},
			wantUpdated: true,
			wantBalance: "-25.50",
		},
		{
			name: "available ignored when booked absent",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("900.00"), IsCredit: false, AsOf: t0},
			},
			wantUpdated: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := storage.NewWriterForTest()
			accID := uuid.Must(uuid.NewV4())
			accMock := w.Account.(*storage.MockIAccountWriter)
			accMock.EXPECT().
				FindByIDForUpdate(mock.Anything, accID).
				Return(&account.Account{ID: accID, Type: account.AccountTypeCreditCards}, nil).
				Once()

			if tc.wantUpdated {
				w.Sync.(*storage.MockISyncWriter).EXPECT().
					FindByAccountID(mock.Anything, accID).
					Return(&syncstore.Sync{AccountID: accID}, nil).
					Once()
				accMock.EXPECT().
					Update(mock.Anything, accID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
						return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString(tc.wantBalance))
					})).
					Return(nil).
					Once()
				w.Sync.(*storage.MockISyncWriter).EXPECT().
					SetBalanceAsOf(mock.Anything, accID, t0).
					Return(nil).
					Once()
			}

			syncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: accID}}
			err := syncer.applyBalanceAndLimit(context.Background(), tc.snapshot, nil)
			require.NoError(t, err)
			accMock.AssertExpectations(t)
		})
	}
}

func TestFinanceKitSetAccountBalance_AssetBookedFallbackAndSign(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		snapshot    *FinanceKitBalanceSnapshot
		wantBalance string
	}{
		{
			name: "booked preferred over available when credit",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("50.00"), IsCredit: true, AsOf: t0},
				Booked:    &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("120.00"), IsCredit: true, AsOf: t0},
			},
			wantBalance: "120.00",
		},
		{
			name: "falls back to available when booked absent",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("75.25"), IsCredit: true, AsOf: t0},
			},
			wantBalance: "75.25",
		},
		{
			name: "debit on asset is negative",
			snapshot: &FinanceKitBalanceSnapshot{
				Booked: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("15.00"), IsCredit: false, AsOf: t0},
			},
			wantBalance: "-15.00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := storage.NewWriterForTest()
			accID := uuid.Must(uuid.NewV4())
			accMock := w.Account.(*storage.MockIAccountWriter)
			accMock.EXPECT().
				FindByIDForUpdate(mock.Anything, accID).
				Return(&account.Account{ID: accID, Type: account.AccountTypeCash}, nil).
				Once()
			w.Sync.(*storage.MockISyncWriter).EXPECT().
				FindByAccountID(mock.Anything, accID).
				Return(&syncstore.Sync{AccountID: accID}, nil).
				Once()
			accMock.EXPECT().
				Update(mock.Anything, accID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
					return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString(tc.wantBalance))
				})).
				Return(nil).
				Once()
			w.Sync.(*storage.MockISyncWriter).EXPECT().
				SetBalanceAsOf(mock.Anything, accID, t0).
				Return(nil).
				Once()

			syncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: accID}}
			err := syncer.applyBalanceAndLimit(context.Background(), tc.snapshot, nil)
			require.NoError(t, err)
			accMock.AssertExpectations(t)
		})
	}
}

func TestFinanceKitSetAccountBalance_StaleAsOfIgnored(t *testing.T) {
	w := storage.NewWriterForTest()
	accID := uuid.Must(uuid.NewV4())
	existingAsOf := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	olderAsOf := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

	w.Account.(*storage.MockIAccountWriter).EXPECT().
		FindByIDForUpdate(mock.Anything, accID).
		Return(&account.Account{
			ID:   accID,
			Type: account.AccountTypeCash,
		}, nil).
		Once()
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		FindByAccountID(mock.Anything, accID).
		Return(&syncstore.Sync{
			AccountID:   accID,
			BalanceAsOf: &existingAsOf,
		}, nil).
		Once()

	syncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: accID}}
	err := syncer.applyBalanceAndLimit(context.Background(), &FinanceKitBalanceSnapshot{
		Booked: &FinanceKitBalanceEntry{
			Amount:   decimal.RequireFromString("200.00"),
			IsCredit: true,
			AsOf:     olderAsOf,
		},
	}, nil)
	require.NoError(t, err)
	w.Account.(*storage.MockIAccountWriter).AssertNotCalled(t, "Update")
}

func TestFinanceKitSetAccountBalance_CreditLimitCardAndCash(t *testing.T) {
	limit := decimal.RequireFromString("5000.00")

	w := storage.NewWriterForTest()
	cardID := uuid.Must(uuid.NewV4())
	cardMock := w.Account.(*storage.MockIAccountWriter)
	cardMock.EXPECT().
		FindByIDForUpdate(mock.Anything, cardID).
		Return(&account.Account{ID: cardID, Type: account.AccountTypeCreditCards}, nil).
		Once()
	cardMock.EXPECT().
		Update(mock.Anything, cardID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
			return u.CreditLimit != nil && u.CreditLimit.Equal(limit) && u.Balance == nil
		})).
		Return(nil).
		Once()

	cardSyncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: cardID}}
	require.NoError(t, cardSyncer.applyBalanceAndLimit(context.Background(), nil, &limit))
	cardMock.AssertExpectations(t)

	wCash := storage.NewWriterForTest()
	cashID := uuid.Must(uuid.NewV4())
	wCash.Account.(*storage.MockIAccountWriter).EXPECT().
		FindByIDForUpdate(mock.Anything, cashID).
		Return(&account.Account{ID: cashID, Type: account.AccountTypeCash}, nil).
		Once()

	cashSyncer := &financeKitSyncer{writer: wCash, link: &fkstore.AccountLink{AccountID: cashID}}
	err := cashSyncer.applyBalanceAndLimit(context.Background(), nil, &limit)
	require.ErrorIs(t, err, ErrFinanceKitCreditLimitOnCashAccount)
}
