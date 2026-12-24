package agentupkeep

import (
	"context"
	"errors"
)

var errCheckLate = errors.New("the check did not finish")

// codexCheck: Windows installs are left alone for now.
type codexCheck struct{ Program, Dir, PATH, Mewla string }

func (codexCheck) Run(context.Context) (string, error) { return "", errCheckLate }
