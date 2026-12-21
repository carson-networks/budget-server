package main

import (
	"context"
	"os/signal"
	"sync"
	"syscall"

	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/api"
	"github.com/carson-networks/budget-server/internal/auth"
	"github.com/carson-networks/budget-server/internal/config"
	"github.com/carson-networks/budget-server/internal/logging"
	"github.com/carson-networks/budget-server/internal/operator"
	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
	"github.com/carson-networks/budget-server/internal/settings"
	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
	"github.com/carson-networks/budget-server/internal/sync/providers"
	syncscheduler "github.com/carson-networks/budget-server/internal/sync/scheduler"
)

func main() {
	logger := logging.SetupLogging()
	logrus.Info("budget-server starting")

	envConfig, err := config.ProcessEnvironmentVariables()
	if err != nil {
		logrus.WithError(err).Fatal("config.ProcessEnvironmentVariables")
	}

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	// Wrap sigCtx so returning early from Serve still cancels the scheduler before wg.Wait.
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	dbStorage := storage.NewStorage(envConfig)

	op := operator.NewOperatorDelegator(dbStorage, 4)
	op.Start()
	defer op.Stop()

	plaid := plaidclient.NewClient(envConfig.PlaidClientID, envConfig.PlaidSecret, envConfig.PlaidEnv)

	syncRegistry := budgetsync.NewRegistry()
	syncRegistry.Register(providers.NewPlaidProvider(plaid))
	syncRegistry.Register(providers.NewFinanceKitProvider())
	orchestrator := budgetsync.NewOrchestrator(syncRegistry, dbStorage)
	settingsNotifier := settings.NewNotifier()

	syncChanges, unsubscribeSync := settingsNotifier.SubscribeSync()
	defer unsubscribeSync()

	plaidScheduler := syncscheduler.New(
		"sync:plaid",
		syncstore.SyncType_Plaid,
		orchestrator,
		func(ctx context.Context) (settingsstore.ProviderSyncSettings, error) {
			cfg, err := dbStorage.Read().InstanceSettings.GetSync(ctx)
			if err != nil {
				return settingsstore.ProviderSyncSettings{}, err
			}
			return cfg.Plaid, nil
		},
		syncChanges,
		logger,
	)

	var wg sync.WaitGroup
	wg.Go(func() {
		plaidScheduler.Run(ctx)
	})

	connectSrv := api.ConnectServer{
		Logger:           logger,
		Port:             "9447",
		Storage:          dbStorage,
		Operator:         op,
		PlaidClient:      plaid,
		Orchestrator:     orchestrator,
		AuthStore:        auth.NewStorageStore(dbStorage),
		SettingsNotifier: settingsNotifier,
	}
	connectSrv.Serve(ctx)

	cancel()
	wg.Wait()
	logger.Info("budget-server stopped")
}
