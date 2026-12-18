package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/remote"
)

// runAccountCommand shows and changes how this computer's Mewla account signs
// in: mewla account, mewla account add [-with M], mewla account remove M.
func runAccountCommand(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla account", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", "", "state directory for daemon identity and trusted devices")
	with := fs.String("with", "", "with add: google, apple, github or email (default: choose on the page)")
	noBrowser := fs.Bool("no-browser", false, "with add: do not open the page automatically")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla account [add [-with METHOD] | remove METHOD [ADDRESS]] [flags]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Show how your Mewla account signs in: Google, Apple, GitHub or email.")
		fmt.Fprintln(stderr, "add signs in with one more of them, so any of them reaches this account;")
		fmt.Fprintln(stderr, "remove takes one off (an account keeps at least one).")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	action, rest := "", args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, rest = args[0], args[1:]
	}
	// Flags may come before or after the method: mewla account remove google -state-dir X.
	var positional []string
	for {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	resolvedStateDir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	config, ok, err := remote.LoadAccount(resolvedStateDir)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("this computer is not signed in to a Mewla account; sign in first: mewla login")
	}
	authManager, err := auth.NewManager(resolvedStateDir)
	if err != nil {
		return fmt.Errorf("initialize auth manager: %w", err)
	}
	client, err := remote.NewClient(config.ServiceURL, config.ServiceCAPEM, authManager)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch action {
	case "", "methods", "list":
		if len(positional) != 0 {
			return fmt.Errorf("unexpected arguments: %s", strings.Join(positional, " "))
		}
		account, err := client.Account(ctx)
		if err != nil {
			return accountError(err)
		}
		printAccount(stderr, account)
		return nil
	case "remove":
		if len(positional) < 1 || len(positional) > 2 {
			return errors.New("usage: mewla account remove METHOD [ADDRESS]")
		}
		subject := ""
		if len(positional) == 2 {
			subject = positional[1]
		}
		account, err := client.RemoveMethod(ctx, strings.ToLower(positional[0]), subject)
		if err != nil {
			return accountError(err)
		}
		printAccount(stderr, account)
		return nil
	case "add":
		if len(positional) != 0 {
			return fmt.Errorf("unexpected arguments: %s", strings.Join(positional, " "))
		}
		return addSignInMethod(ctx, stderr, resolvedStateDir, client, strings.ToLower(strings.TrimSpace(*with)), !*noBrowser)
	}
	return fmt.Errorf("unknown action %q; see mewla account -help", action)
}

func accountError(err error) error {
	var service *remote.ServiceError
	switch {
	case errors.Is(err, remote.ErrSignedOut):
		return errors.New("the service no longer knows this computer; sign in again: mewla login")
	case errors.As(err, &service) && service.Code == "last_method":
		return errors.New("an account keeps at least one way to sign in; add another first: mewla account add")
	case errors.As(err, &service) && service.Status == 404:
		return errors.New("that sign-in method is not on this account")
	}
	return err
}

func printAccount(w io.Writer, account remote.Account) {
	fmt.Fprintf(w, "Mewla account %s\n", account.Login)
	names := map[string]string{"google": "Google", "apple": "Apple", "github": "GitHub", "email": "Email", "dev": "Development"}
	for _, method := range account.Methods {
		name := names[method.Method]
		if name == "" {
			name = method.Method
		}
		detail := method.Email
		if method.Method == "github" || method.Method == "dev" {
			detail = method.Name
		}
		if detail == "" {
			detail = method.Name
		}
		fmt.Fprintf(w, "  %-8s %s\n", name, detail)
	}
}

// addSignInMethod signs in once more with another method, which joins this
// computer's account.
func addSignInMethod(ctx context.Context, w io.Writer, stateDir string, client *remote.Client, method string, openBrowser bool) error {
	identity, err := link.LoadOrCreateTransportIdentity(stateDir, nil)
	if err != nil {
		return fmt.Errorf("initialize transport identity: %w", err)
	}
	start, err := client.StartLink(ctx, identity.RouteID)
	if err != nil {
		return accountError(err)
	}
	if method == "email" {
		if err := emailSignIn(ctx, w, client, start, remoteLoginOptions{method: "email", input: os.Stdin}); err != nil {
			return err
		}
	} else {
		showSignIn(w, start, method, openBrowser, "Sign in with the method to add to your Mewla account.")
	}
	interval := time.Duration(start.IntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	wait := interval
	if method == "email" {
		wait = 0
	}
	for {
		select {
		case <-ctx.Done():
			return errors.New("cancelled")
		case <-time.After(wait):
		}
		wait = interval
		_, err := client.PollLogin(ctx, start.LoginID)
		if errors.Is(err, remote.ErrLoginPending) {
			if start.ExpiresAtMS > 0 && time.Now().After(time.UnixMilli(start.ExpiresAtMS)) {
				return errors.New("the sign-in expired; run mewla account add again")
			}
			continue
		}
		var service *remote.ServiceError
		if errors.As(err, &service) && service.Code == "taken" {
			return errors.New("that account already belongs to another Mewla account; sign in with it there and remove it first")
		}
		if err != nil {
			return err
		}
		account, err := client.Account(ctx)
		if err != nil {
			return accountError(err)
		}
		fmt.Fprintln(w)
		printAccount(w, account)
		return nil
	}
}
