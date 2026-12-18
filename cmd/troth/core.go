package main

import (
	"errors"
	"fmt"

	"troth/internal/adapter/engines"
	"troth/internal/adapter/mssql"
	"troth/internal/adapter/mysql"
	"troth/internal/adapter/postgres"
	"troth/internal/adapter/sqlite"
	"troth/internal/api"
	"troth/internal/config"
	"troth/internal/core"
	"troth/internal/fakecore"
	m "troth/internal/model"
	"troth/internal/platform"
)

// credentialService names this program's entries in the system credential store.
const credentialService = "troth"

// newCore returns the core the window talks to. Made-up data is used only when
// asked for with --demo; a failure here is an error, never a fall back to it.
func newCore(demo bool, configDir string) (c api.Core, isFake bool, err error) {
	if demo {
		return fakecore.NewDemo(), true, nil
	}
	st, err := config.Open(configDir)
	if err != nil {
		return nil, false, fmt.Errorf("the configuration could not be opened: %w", err)
	}
	real, err := core.New(adapters(), storedCredentials{platform.NewCredentials(credentialService)}, st, core.SystemClock, core.Limits{})
	if err != nil {
		return nil, false, err
	}
	return real, false, nil
}

// adapters gives each engine its own adapter. A profile is opened only by
// the adapter of its engine, never tried with another one.
func adapters() m.Adapter {
	return engines.New(map[string]m.Adapter{
		m.EngineSQLServer: mssql.New(mssql.Options{}),
		m.EnginePostgres:  postgres.New(postgres.Options{}),
		m.EngineMySQL:     mysql.New(mysql.Options{}),
		m.EngineSQLite:    sqlite.New(sqlite.Options{}),
	})
}

// storedCredentials joins the platform's credential store to the core.
type storedCredentials struct{ store platform.Credentials }

func (s storedCredentials) Get(id m.ProfileID) (string, bool, error) {
	pw, err := s.store.Get(string(id))
	if errors.Is(err, platform.ErrNoPassword) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return pw, true, nil
}

func (s storedCredentials) Set(id m.ProfileID, pw string) error { return s.store.Set(string(id), pw) }

func (s storedCredentials) Delete(id m.ProfileID) error {
	if err := s.store.Delete(string(id)); err != nil && !errors.Is(err, platform.ErrNoPassword) {
		return err
	}
	return nil
}
