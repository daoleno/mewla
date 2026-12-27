package agentupkeep

import (
	"context"
	"errors"
)

var errCheckLate = errors.New("the check did not finish")

// Windows installs are left alone for now (keeper.off).

func checkCodex(context.Context, trial, string) (verdict, error) { return verdict{}, errCheckLate }
func checkGrok(context.Context, trial) (verdict, error)          { return verdict{}, errCheckLate }
func checkPi(context.Context, trial) (verdict, error)            { return verdict{}, errCheckLate }
func checkOpenCode(context.Context, trial) (verdict, error)      { return verdict{}, errCheckLate }
func checkClaude(context.Context, trial) (verdict, error)        { return verdict{}, errCheckLate }
func checkAgy(context.Context, trial) (verdict, error)           { return verdict{}, errCheckLate }
