package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/internal/auth"
	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	budget "github.com/carson-networks/budget-server/internal/connecthandlers/gen/budget/v1"
	category "github.com/carson-networks/budget-server/internal/connecthandlers/gen/category/v1"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	plaid "github.com/carson-networks/budget-server/internal/connecthandlers/gen/plaid/v1"
	settingspb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	transaction "github.com/carson-networks/budget-server/internal/connecthandlers/gen/transaction/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	v1Account "github.com/carson-networks/budget-server/internal/connecthandlers/v1/account"
	v1APIKey "github.com/carson-networks/budget-server/internal/connecthandlers/v1/apikey"
	v1Budget "github.com/carson-networks/budget-server/internal/connecthandlers/v1/budget"
	v1Category "github.com/carson-networks/budget-server/internal/connecthandlers/v1/category"
	v1FinanceKit "github.com/carson-networks/budget-server/internal/connecthandlers/v1/financekit"
	v1Plaid "github.com/carson-networks/budget-server/internal/connecthandlers/v1/plaid"
	v1Settings "github.com/carson-networks/budget-server/internal/connecthandlers/v1/settings"
	v1Transaction "github.com/carson-networks/budget-server/internal/connecthandlers/v1/transaction"
	"github.com/carson-networks/budget-server/internal/operator"
	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
	"github.com/carson-networks/budget-server/internal/settings"
	"github.com/carson-networks/budget-server/internal/storage"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
)

type ConnectServer struct {
	Logger           *logrus.Logger
	Port             string
	Storage          *storage.Storage
	Operator         *operator.OperatorDelegator
	PlaidClient      *plaidclient.Client
	Orchestrator     *budgetsync.Orchestrator
	AuthStore        auth.Store
	SettingsNotifier *settings.Notifier
}

// Handler builds the HTTP handler with all Connect services mounted.
func (c *ConnectServer) Handler() http.Handler {
	deps := connecthandlers.Deps{
		Storage:          c.Storage,
		Operator:         c.Operator,
		PlaidClient:      c.PlaidClient,
		Orchestrator:     c.Orchestrator,
		SettingsNotifier: c.SettingsNotifier,
	}

	accountSvc := &v1Account.Service{Deps: deps}
	transactionSvc := &v1Transaction.Service{Deps: deps}
	categorySvc := &v1Category.Service{Deps: deps}
	budgetSvc := &v1Budget.Service{Deps: deps}
	plaidSvc := &v1Plaid.Service{Deps: deps}
	apiKeySvc := &v1APIKey.Service{Deps: deps}
	financeKitSvc := &v1FinanceKit.Service{Deps: deps}
	settingsSvc := &v1Settings.Service{Deps: deps}

	connectServer := connect.NewServer()
	account.RegisterAccountServiceHandler(connectServer, accountSvc)
	transaction.RegisterTransactionServiceHandler(connectServer, transactionSvc)
	category.RegisterCategoryServiceHandler(connectServer, categorySvc)
	budget.RegisterBudgetServiceHandler(connectServer, budgetSvc)
	plaid.RegisterPlaidServiceHandler(connectServer, plaidSvc)
	apikey.RegisterAPIKeyServiceHandler(connectServer, apiKeySvc)
	settingspb.RegisterSettingsServiceHandler(connectServer, settingsSvc)

	// Apply bearer auth only to FinanceKitService; existing web services stay unwrapped.
	financeKitServer := connect.NewServer(NewAuthInterceptor(c.AuthStore, c.Logger, time.Now))
	financekit.RegisterFinanceKitServiceHandler(financeKitServer, financeKitSvc)

	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer)
	connecthttp.Mount(mux, financeKitServer)

	return LoggingMiddleware(c.Logger)(mux)
}

// Serve starts the Connect HTTP server until ctx is cancelled or listening fails.
func (c *ConnectServer) Serve(ctx context.Context) {
	ln, err := net.Listen("tcp", ":"+c.Port)
	if err != nil {
		c.Logger.WithError(err).WithField("port", c.Port).Error("ConnectServer.Serve.listen error")
		return
	}
	c.serve(ctx, ln)
}

func (c *ConnectServer) serve(ctx context.Context, ln net.Listener) {
	server := http.Server{
		Handler:           c.Handler(),
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       10 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	c.Logger.WithField("addr", ln.Addr().String()).Info("ConnectServer.Serve.listening")

	serveDone := make(chan struct{})
	var shutdownWG sync.WaitGroup
	shutdownWG.Go(func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdownCtx); err != nil {
				c.Logger.WithError(err).Error("ConnectServer.Serve.shutdown error")
			}
		case <-serveDone:
		}
	})

	if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		c.Logger.WithError(err).Error("ConnectServer.Serve.listen error")
	}
	close(serveDone)
	shutdownWG.Wait()
	c.Logger.Info("ConnectServer.Serve.shutting down")
}
