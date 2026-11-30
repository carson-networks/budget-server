package config

import (
	"fmt"
	"os"
)

type Config struct {
	PostgresAddress  string
	PostgresPort     string
	PostgresDB       string
	PostgresUsername string
	PostgresPassword string
	PlaidClientID    string
	PlaidSecret      string
	PlaidEnv         string // "sandbox", or "production"
}

func ProcessPostgresEnvironmentVariables() *Config {
	// In all cases the default behavior should be for the docker compose setup
	env := Config{
		PostgresAddress:  "localhost",
		PostgresPort:     "5433",
		PostgresDB:       "postgres",
		PostgresUsername: "postgres",
		PostgresPassword: "testpassword",
	}

	if v := os.Getenv("POSTGRES_ADDRESS"); len(v) != 0 {
		env.PostgresAddress = v
	}
	if v := os.Getenv("POSTGRES_PORT"); len(v) != 0 {
		env.PostgresPort = v
	}
	if v := os.Getenv("POSTGRES_DB"); len(v) != 0 {
		env.PostgresDB = v
	}
	if v := os.Getenv("POSTGRES_USERNAME"); len(v) != 0 {
		env.PostgresUsername = v
	}
	if v := os.Getenv("POSTGRES_PASSWORD"); len(v) != 0 {
		env.PostgresPassword = v
	}

	return &env
}

func ProcessEnvironmentVariables() (*Config, error) {
	env := ProcessPostgresEnvironmentVariables()

	envPlaidClientID := os.Getenv("PLAID_CLIENT_ID")
	envPlaidSecret := os.Getenv("PLAID_SECRET")
	envPlaidEnv := os.Getenv("PLAID_ENVIRONMENT")

	if len(envPlaidClientID) != 0 {
		env.PlaidClientID = envPlaidClientID
	}

	if len(envPlaidSecret) != 0 {
		env.PlaidSecret = envPlaidSecret
	}

	if len(envPlaidEnv) != 0 {
		env.PlaidEnv = envPlaidEnv
	} else {
		env.PlaidEnv = "sandbox"
	}

	if env.PlaidClientID == "" || env.PlaidSecret == "" {
		return nil, fmt.Errorf("PLAID_CLIENT_ID and PLAID_SECRET must both be set")
	}

	return env, nil
}
