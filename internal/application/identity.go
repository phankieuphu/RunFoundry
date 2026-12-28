package application

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"runfoundry/config"
	database_provider "runfoundry/internal/adapters/database/provider"
	"runfoundry/internal/adapters/password"
	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

// Environment variables tuning multi-user sessions (Go durations such as
// 30m or 12h).
const (
	EnvSessionIdleTimeout = "RUNFOUNDRY_SESSION_IDLE_TIMEOUT"
	EnvSessionMaxLifetime = "RUNFOUNDRY_SESSION_MAX_LIFETIME"
)

func envDuration(name string) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration such as 30m", name)
	}
	return d, nil
}

// newIdentityService wires individual accounts on the run database.
func newIdentityService(repo ports.IdentityRepository) (*services.IdentityService, error) {
	idle, err := envDuration(EnvSessionIdleTimeout)
	if err != nil {
		return nil, err
	}
	lifetime, err := envDuration(EnvSessionMaxLifetime)
	if err != nil {
		return nil, err
	}
	return services.NewIdentityService(repo, services.IdentityOptions{Mode: entity.AuthModeMultiUser,
		Hasher: password.New(password.DefaultParams), Logger: slog.Default(), SessionIdle: idle, SessionAbsolute: lifetime})
}

// usersCommand runs runfoundry users <action> against the database: the
// trusted local administration of multi-user mode.
func usersCommand(ctx context.Context, cfg config.Config, stdin io.Reader, stdout io.Writer) error {
	db, err := database_provider.OpenAdmin(ctx, cfg.EffectiveDatabase(), databaseSchema(cfg.Live))
	if err != nil {
		return err
	}
	defer db.Close()
	identity, err := newIdentityService(repository.NewIdentityRepository(db))
	if err != nil {
		return err
	}
	switch cfg.UsersAction {
	case config.UsersBootstrapAdmin:
		secret, err := readNewPassword(stdin, stdout)
		if err != nil {
			return err
		}
		user, err := identity.BootstrapAdmin(ctx, ports.NewUser{Username: cfg.Username, DisplayName: cfg.DisplayName, Email: cfg.Email}, secret)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Created administrator %s (%s).\nStart RunFoundry with -auth-mode multi_user (or %s=multi_user) and sign in.\n",
			user.Username, user.ID, config.EnvAuthMode)
		return nil
	case config.UsersRecoverAdmin:
		user, reset, err := identity.RecoverAdmin(ctx, cfg.Username)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s is now an active administrator; their sessions and tokens were revoked.\n", user.Username)
		fmt.Fprintf(stdout, "One-time password reset secret (expires %s):\n%s\n", reset.ExpiresAt.Local().Format(time.RFC1123), reset.Secret)
		fmt.Fprintln(stdout, "Enter it on the sign-in page's reset form (POST /api/auth/reset). It is shown only once.")
		return nil
	}
	return fmt.Errorf("unknown users action %q", cfg.UsersAction)
}

// readNewPassword prompts twice without echo on a terminal; otherwise it
// reads one line, for automation.
func readNewPassword(stdin io.Reader, stdout io.Writer) (string, error) {
	if file, ok := stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(stdout, "Password (at least 15 characters): ")
		first, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(stdout)
		if err != nil {
			return "", err
		}
		fmt.Fprint(stdout, "Repeat the password: ")
		second, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(stdout)
		if err != nil {
			return "", err
		}
		if string(first) != string(second) {
			return "", errors.New("the passwords do not match")
		}
		return string(first), nil
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
