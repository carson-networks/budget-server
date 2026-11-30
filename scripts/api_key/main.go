package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/auth"
	"github.com/carson-networks/budget-server/internal/config"
	"github.com/carson-networks/budget-server/internal/storage"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

type keyManager interface {
	Create(ctx context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error)
	List(ctx context.Context) ([]*apikeystore.APIKey, error)
	FindByID(ctx context.Context, id uuid.UUID) (*apikeystore.APIKey, error)
	Revoke(ctx context.Context, id uuid.UUID, revokedAt time.Time) error
}

type storageKeyManager struct {
	storage *storage.Storage
}

func (m *storageKeyManager) Create(ctx context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error) {
	w, err := m.storage.Write(ctx)
	if err != nil {
		return nil, err
	}
	key, err := w.APIKeys.Create(ctx, create)
	if err != nil {
		_ = w.Rollback()
		return nil, err
	}
	if err := w.Commit(); err != nil {
		return nil, err
	}
	return key, nil
}

func (m *storageKeyManager) List(ctx context.Context) ([]*apikeystore.APIKey, error) {
	return m.storage.Read().APIKeys.List(ctx)
}

func (m *storageKeyManager) FindByID(ctx context.Context, id uuid.UUID) (*apikeystore.APIKey, error) {
	return m.storage.Read().APIKeys.FindByID(ctx, id)
}

func (m *storageKeyManager) Revoke(ctx context.Context, id uuid.UUID, revokedAt time.Time) error {
	w, err := m.storage.Write(ctx)
	if err != nil {
		return err
	}
	if err := w.APIKeys.Revoke(ctx, id, revokedAt); err != nil {
		_ = w.Rollback()
		return err
	}
	return w.Commit()
}

func main() {
	env := config.ProcessPostgresEnvironmentVariables()
	dbStorage := storage.NewStorage(env)
	mgr := &storageKeyManager{storage: dbStorage}

	if err := run(context.Background(), os.Args[1:], mgr, os.Stdout, os.Stderr, time.Now); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, mgr keyManager, stdout, stderr io.Writer, now func() time.Time) error {
	if len(args) == 0 {
		printUsage(stderr)
		return fmt.Errorf("missing command")
	}

	switch args[0] {
	case "create":
		if len(args) != 2 {
			printUsage(stderr)
			return fmt.Errorf("usage: create <name>")
		}
		name := strings.TrimSpace(args[1])
		if name == "" {
			return fmt.Errorf("key name must not be empty")
		}
		token, hash, err := auth.GenerateKey()
		if err != nil {
			return fmt.Errorf("generate key: %w", err)
		}
		key, err := mgr.Create(ctx, &apikeystore.APIKeyCreate{
			Name:    name,
			KeyHash: hash,
		})
		if err != nil {
			return fmt.Errorf("create key: %w", err)
		}
		fmt.Fprintf(stderr, "Created API key %s (%s). Save this key now; it will not be shown again.\n", key.ID, key.Name)
		fmt.Fprintln(stdout, token)
		return nil

	case "list":
		if len(args) != 1 {
			printUsage(stderr)
			return fmt.Errorf("usage: list")
		}
		keys, err := mgr.List(ctx)
		if err != nil {
			return fmt.Errorf("list keys: %w", err)
		}
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tCREATED\tLAST USED\tREVOKED")
		for _, k := range keys {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				k.ID,
				k.Name,
				k.CreatedAt.UTC().Format(time.RFC3339),
				formatOptionalTime(k.LastUsedAt),
				formatOptionalTime(k.RevokedAt),
			)
		}
		return tw.Flush()

	case "revoke":
		if len(args) != 2 {
			printUsage(stderr)
			return fmt.Errorf("usage: revoke <id>")
		}
		id, err := uuid.FromString(args[1])
		if err != nil {
			return fmt.Errorf("invalid key id %q: %w", args[1], err)
		}
		key, err := mgr.FindByID(ctx, id)
		if err != nil {
			return fmt.Errorf("find key: %w", err)
		}
		if key == nil {
			return fmt.Errorf("API key not found: %s", id)
		}
		if key.RevokedAt != nil {
			return fmt.Errorf("API key %s (%s) is already revoked", key.ID, key.Name)
		}
		if err := mgr.Revoke(ctx, id, now().UTC()); err != nil {
			return fmt.Errorf("revoke key: %w", err)
		}
		fmt.Fprintf(stdout, "Revoked API key %s (%s)\n", key.ID, key.Name)
		return nil

	default:
		printUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func formatOptionalTime(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  budget-server-key create <name>")
	fmt.Fprintln(w, "  budget-server-key list")
	fmt.Fprintln(w, "  budget-server-key revoke <id>")
}
