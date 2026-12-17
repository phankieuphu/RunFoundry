package github

import (
	"context"
	"errors"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// accountGH answers auth status, auth token and api user like a gh with two
// accounts, and reports the token each call ran with.
const accountGH = `case "$1 $2" in
"auth status") echo '{"hosts":{"github.com":[{"login":"main","active":true,"state":"success"},{"login":"work","active":false,"state":"success"},{"login":"gone","active":false,"state":"error"}]}}' ;;
"auth token") [ -z "$GH_TOKEN" ] || { echo "token leaked into auth token" >&2; exit 1; }; echo "tok-$6" ;;
"api user") if [ -n "$GH_TOKEN" ]; then echo "${GH_TOKEN#tok-}"; else echo main; fi ;;
esac`

func TestAccountsListsSignedInAccountsActiveFirst(t *testing.T) {
	cli, _ := fakeGH(t, accountGH)
	accounts, err := cli.Accounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.GitHubAccount{{Login: "main", Active: true}, {Login: "work"}}
	if len(accounts) != 2 || accounts[0] != want[0] || accounts[1] != want[1] {
		t.Fatalf("accounts = %+v", accounts)
	}
}

func TestCallsRunAsTheChosenAccount(t *testing.T) {
	cli, _ := fakeGH(t, accountGH)
	t.Setenv("GH_TOKEN", "from-the-app-env")
	account, err := cli.Account(ports.WithGitHubAccount(context.Background(), "work"))
	if err != nil {
		t.Fatal(err)
	}
	if account.Login != "work" {
		t.Fatalf("ran as %q, want work", account.Login)
	}
	if _, err := cli.Token(context.Background(), "bad login"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("bad login: %v", err)
	}
}
