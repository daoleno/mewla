package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/friends"
)

// newFriendsArtist is the image model behind the creator's comics and
// drawings: the person's connected Onlora account, asked like any plugin
// call, so what they switched off in Extensions stays off. handle is the
// daemon's plugin manager, or the control socket from the command line.
func newFriendsArtist(handle func(context.Context, connections.Request) (connections.Response, error), stateDir string) *friends.Artist {
	return &friends.Artist{
		StatePath: filepath.Join(friends.NewStore(stateDir).Dir, "artist.json"),
		Accounts: func(ctx context.Context) ([]friends.ArtistAccount, error) {
			response, err := handle(ctx, connections.Request{Action: "list"})
			if err != nil {
				return nil, err
			}
			var out []friends.ArtistAccount
			for _, account := range response.Accounts {
				if account.Integration != "onlora" || !account.Enabled || account.Status == "disconnected" {
					continue
				}
				tools, err := handle(ctx, connections.Request{Action: "describe", ID: account.ID})
				if err != nil {
					return nil, err
				}
				allowed := map[string]bool{}
				for _, tool := range tools.Matches {
					allowed[tool.Name] = tool.Allowed
				}
				out = append(out, friends.ArtistAccount{ID: account.ID, Allowed: allowed})
			}
			return out, nil
		},
		Call: func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
			raw, err := json.Marshal(args)
			if err != nil {
				return nil, err
			}
			response, err := handle(ctx, connections.Request{Action: "invoke", ID: account, Tool: tool, Arguments: raw})
			if err != nil {
				return nil, err
			}
			if len(response.Result) == 0 {
				return nil, errors.New("Onlora sent no answer")
			}
			return response.Result, nil
		},
	}
}
