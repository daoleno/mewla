//go:build !linux

package vdisplay

import (
	"context"
	"errors"
	"image"
	"time"
)

var errUnsupported = errors.New("virtual displays are only available on Linux")

// Service is not available off Linux; every call says so.
type Service struct{}

// NewService returns the stub.
func NewService(string) *Service { return &Service{} }

func (*Service) Act(context.Context, string, Action) (Result, error)      { return Result{}, errUnsupported }
func (*Service) View(string) (*Viewer, error)                             { return nil, errUnsupported }
func (*Service) Glance(string) (*Viewer, error)                           { return nil, errUnsupported }
func (*Service) Halt(string) error                                        { return errUnsupported }
func (*Service) Resume(string) error                                      { return errUnsupported }
func (*Service) List() []Info                                             { return nil }
func (*Service) SetAlive(func(string) bool)                               {}
func (*Service) SetNames(func(string) string)                             {}
func (*Service) SetIdleClose(time.Duration, func(string, string, string)) {}
func (*Service) SetEvictable(func(string) bool)                           {}
func (*Service) SetResting(func(string) bool)                             {}
func (*Service) Rested(string)                                            {}
func (*Service) InUse(string) bool                                        { return false }
func (*Service) Capability() error                                        { return Capability() }
func (*Service) Forget(string)                                            {}
func (*Service) Close()                                                   {}

func (*Service) Begin(string) error                              { return nil }
func (*Service) End(string) []string                             { return nil }
func (*Service) Windows(string, int)                             {}
func (*Service) DisplayEnv(context.Context) (int, string, error) { return 0, "", errUnsupported }
func (*Service) Monitor(context.Context, string) (image.Rectangle, error) {
	return image.Rectangle{}, errUnsupported
}

// Adopt takes back nothing: only Linux has an agent screen.
func (s *Service) Adopt() int { return 0 }

// Detach lets go of nothing.
func (s *Service) Detach() {}

// StableRoot has no directory to give: only Linux has an agent screen.
func StableRoot(string) (string, error) { return "", nil }

func (*Service) SetReflower(Reflower)       {}
func (*Service) PageHost(string, string)    {}
func (*Service) Pin(string, int, int) error { return nil }

func (*Service) SetKeep(func(string, bool))         {}
func (*Service) SetPersonDone(func(string, string)) {}
func (*Service) Leave(string, string) error         { return errUnsupported }
func (*Service) Kept(string) bool                   { return false }
func (*Service) HandOff(string) bool                { return false }
func (*Service) CloseHandoff(string) error          { return errUnsupported }
