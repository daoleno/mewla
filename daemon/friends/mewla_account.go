package friends

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/remote"
)

// DeleteMewlaAccount deletes this computer's Mewla account at the service: every
// way to sign in and every computer signed in with it. What only this computer's
// sign-in can reach goes first, while it can still speak for the account: the
// Friends person and everything they made, then the agents' mail addresses
// (releaseMail, may be nil). A step that fails leaves the account signed in, so
// the person can try again. hadFriends is whether a Friends account was deleted.
func (l *Local) DeleteMewlaAccount(ctx context.Context, releaseMail func(context.Context) error) (hadFriends bool, err error) {
	config, signedIn, err := remote.LoadAccount(l.StateDir)
	if err != nil {
		return false, err
	}
	if !signedIn {
		return false, remote.ErrSignedOut
	}
	client, err := remote.NewClient(config.ServiceURL, config.ServiceCAPEM, l.Auth)
	if err != nil {
		return false, err
	}
	_, had := l.Account()
	err = l.DeleteAccount(ctx)
	var refused *ServiceError
	switch {
	case errors.As(err, &refused) && refused.Status == http.StatusNotFound:
	case err != nil:
		return false, fmt.Errorf("delete your Friends data first: %w", err)
	default:
		hadFriends = had
	}
	if releaseMail != nil {
		if err := releaseMail(ctx); err != nil {
			return hadFriends, fmt.Errorf("release your agents' mail addresses first: %w", err)
		}
	}
	if err := client.DeleteAccount(ctx); err != nil {
		return hadFriends, fmt.Errorf("delete the account at the service: %w", err)
	}
	if err := remote.RemoveSignIn(l.StateDir); err != nil {
		return hadFriends, err
	}
	if book, err := addressbook.New(l.StateDir); err == nil {
		_ = book.Remove(config.URL())
	}
	return hadFriends, nil
}
