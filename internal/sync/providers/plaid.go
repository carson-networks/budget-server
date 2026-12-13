package providers

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/operator/actions"
	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
	"github.com/carson-networks/budget-server/internal/storage"
	plaidstore "github.com/carson-networks/budget-server/internal/storage/plaid"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

type plaidClient interface {
	SyncTransactions(ctx context.Context, accessToken, cursor string) (*plaidclient.SyncResult, error)
	GetAccountBalances(ctx context.Context, accessToken string) ([]plaidclient.AccountBalance, error)
}

type PlaidProvider struct {
	client plaidClient
}

func NewPlaidProvider(client plaidClient) *PlaidProvider {
	return &PlaidProvider{client: client}
}

func (p *PlaidProvider) Type() syncstore.SyncType {
	return syncstore.SyncType_Plaid
}

func (p *PlaidProvider) Sync(ctx context.Context, reader *storage.Reader, accountIDs []uuid.UUID) (*budgetsync.SyncResult, error) {
	items, err := reader.Plaid.ListItemsForSync(ctx, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("listing plaid items: %w", err)
	}
	if len(items) == 0 {
		return &budgetsync.SyncResult{}, nil
	}

	byAccount := make(map[uuid.UUID][]actions.IAction)
	var onSuccess []actions.IAction
	var errs []error

	for _, item := range items {
		if err := p.syncItem(ctx, reader, item, byAccount, &onSuccess); err != nil {
			errs = append(errs, err)
		}
	}

	return &budgetsync.SyncResult{ByAccount: byAccount, OnSuccess: onSuccess}, errors.Join(errs...)
}

func (p *PlaidProvider) syncItem(ctx context.Context, reader *storage.Reader, item *plaidstore.PlaidItem, byAccount map[uuid.UUID][]actions.IAction, onSuccess *[]actions.IAction) error {
	links, err := reader.Plaid.ListAccountLinksByItemID(ctx, item.ID)
	if err != nil {
		return fmt.Errorf("listing account links for item %s: %w", item.ID, err)
	}
	plaidToInternal := make(map[string]uuid.UUID, len(links))
	for _, link := range links {
		plaidToInternal[link.PlaidAccountID] = link.AccountID
	}

	added, modified, removed, nextCursor, err := p.fetchAllPages(ctx, item)
	if err != nil {
		return fmt.Errorf("fetching plaid sync pages for item %s: %w", item.ID, err)
	}

	syncByAccount := make(map[uuid.UUID]*actions.PlaidSync, len(links))
	getSync := func(internalAccID uuid.UUID, plaidAccID string) *actions.PlaidSync {
		s, ok := syncByAccount[internalAccID]
		if !ok {
			s = &actions.PlaidSync{
				AccountID:      internalAccID,
				PlaidAccountID: plaidAccID,
			}
			syncByAccount[internalAccID] = s
		}
		return s
	}
	// Seed every linked account so zero-change syncs still touch last_synced_at.
	for _, link := range links {
		getSync(link.AccountID, link.PlaidAccountID)
	}

	for _, t := range append(added, modified...) {
		internalAccID, ok := plaidToInternal[t.PlaidAccountID]
		if !ok {
			continue
		}
		tx, err := normalizePlaidTransaction(t)
		if err != nil {
			return err
		}
		s := getSync(internalAccID, t.PlaidAccountID)
		s.Transactions = append(s.Transactions, tx)
	}

	if len(removed) > 0 {
		removedLinks, err := reader.Plaid.FindTransactionLinksByIDs(ctx, removed)
		if err != nil {
			return fmt.Errorf("finding transaction links for removal: %w", err)
		}
		for _, plaidTxnID := range removed {
			link, ok := removedLinks[plaidTxnID]
			if !ok {
				continue
			}
			internalAccID, ok := plaidToInternal[link.PlaidAccountID]
			if !ok {
				continue
			}
			s := getSync(internalAccID, link.PlaidAccountID)
			s.DeletedIDs = append(s.DeletedIDs, plaidTxnID)
		}
	}

	balances, err := p.client.GetAccountBalances(ctx, item.AccessToken)
	if err != nil {
		return fmt.Errorf("fetching account balances for item %s: %w", item.ID, err)
	}
	balanceAsOf := time.Now().UTC()
	for _, b := range balances {
		internalAccID, ok := plaidToInternal[b.PlaidAccountID]
		if !ok || !b.HasCurrentBalance {
			continue
		}
		bal, err := amountFromPlaidFloat(b.CurrentBalance)
		if err != nil {
			return fmt.Errorf("plaid balance for account %s: %w", b.PlaidAccountID, err)
		}
		s := getSync(internalAccID, b.PlaidAccountID)
		s.Balance = &planner.Balance{
			Amount: bal,
			AsOf:   balanceAsOf,
		}
	}

	for accID, s := range syncByAccount {
		byAccount[accID] = append(byAccount[accID], s)
	}

	*onSuccess = append(*onSuccess, &actions.PlaidUpdateCursor{
		ItemID:     item.ID,
		NextCursor: nextCursor,
	})

	return nil
}

const plaidDateLayout = "2006-01-02"

func parsePlaidDate(dateStr string) (time.Time, error) {
	t, err := time.Parse(plaidDateLayout, dateStr)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse plaid date %q: %w", dateStr, err)
	}
	return t, nil
}

// amountFromPlaidFloat turns Plaid's JSON float amount into a decimal without an extra float64 round-trip.
func amountFromPlaidFloat(f float64) (decimal.Decimal, error) {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Decimal{}, fmt.Errorf("decimal from plaid amount %g: %w", f, err)
	}
	return d, nil
}

func normalizePlaidTransaction(t plaidclient.SyncTransaction) (planner.IncomingTransaction, error) {
	date, err := parsePlaidDate(t.Date)
	if err != nil {
		return planner.IncomingTransaction{}, err
	}
	amount, err := amountFromPlaidFloat(t.Amount)
	if err != nil {
		return planner.IncomingTransaction{}, err
	}
	return planner.IncomingTransaction{
		Transaction: planner.Transaction{
			ExternalID:   t.PlaidTransactionID,
			Amount:       amount.Neg(),
			Name:         t.Name,
			MerchantName: t.MerchantName,
			Date:         date,
			Pending:      t.Pending,
		},
	}, nil
}

func (p *PlaidProvider) fetchAllPages(ctx context.Context, item *plaidstore.PlaidItem) (
	added []plaidclient.SyncTransaction,
	modified []plaidclient.SyncTransaction,
	removed []string,
	nextCursor string,
	err error,
) {
	syncCtx := ctx
	if item.Cursor == "" {
		var cancel context.CancelFunc
		syncCtx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}

	const maxPages = 1000
	cursor := item.Cursor
	for page := range maxPages {
		result, syncErr := p.client.SyncTransactions(syncCtx, item.AccessToken, cursor)
		if syncErr != nil {
			return nil, nil, nil, "", syncErr
		}

		added = append(added, result.Added...)
		modified = append(modified, result.Modified...)
		removed = append(removed, result.Removed...)

		cursor = result.NextCursor
		if !result.HasMore {
			break
		}
		if page == maxPages-1 {
			return nil, nil, nil, "", fmt.Errorf("plaid sync exceeded %d pages for item %s", maxPages, item.ID)
		}
	}

	return added, modified, removed, cursor, nil
}
