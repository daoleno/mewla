package computers

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/daoleno/mewla/daemon/watcher"
)

// Everything a ledger call carries is written as JSON. A field that cannot be
// (a function) fails every call that carries it, empty or not: no agent of a
// Worker on another computer was started again from 0.4.42 to 0.5.15.
func TestLedgerCallsCarryOnlyWhatJSONCan(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(path string, of reflect.Type)
	walk = func(path string, of reflect.Type) {
		switch of.Kind() {
		case reflect.Func, reflect.Chan, reflect.Complex64, reflect.Complex128, reflect.UnsafePointer:
			t.Errorf("%s is a %s", path, of)
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			walk(path, of.Elem())
		case reflect.Struct:
			if seen[of] {
				return
			}
			seen[of] = true
			for i := 0; i < of.NumField(); i++ {
				if field := of.Field(i); field.IsExported() && field.Tag.Get("json") != "-" {
					walk(path+"."+field.Name, field.Type)
				}
			}
		}
	}
	walk("args", reflect.TypeFor[ledgerArgs]())
	walk("reply", reflect.TypeFor[ledgerReply]())
	for name, value := range map[string]any{
		"plan":   ledgerReply{Plan: &watcher.AgentRelaunchPlan{}},
		"report": ledgerArgs{End: &watcher.AgentEnd{}, Plan: &watcher.AgentRelaunchPlan{}},
	} {
		if _, err := json.Marshal(value); err != nil {
			t.Errorf("an empty %s: %v", name, err)
		}
	}
}

// A computer whose Mewla predates completing the launch itself gets no plan:
// it would start the agent without its Worker environment.
func TestAnOutdatedRunnerGetsNoRelaunchPlan(t *testing.T) {
	raw, _ := json.Marshal(ledgerArgs{SessionID: "rw-1", End: &watcher.AgentEnd{SessionID: "rw-1"}})
	_, err := applyLedger(planningLedger{t: t}, ledgerPlanRelaunch, raw, func(_, _ []string) error { return nil })
	if ErrorCode(err) != "outdated" {
		t.Fatalf("err = %v", err)
	}
}

type planningLedger struct {
	watcher.TurnLedger
	t *testing.T
}

func (l planningLedger) PlanAgentRelaunch(watcher.AgentEnd) (watcher.AgentRelaunchPlan, error) {
	l.t.Error("a plan was made")
	return watcher.AgentRelaunchPlan{}, nil
}
func (planningLedger) RecordAgentRelaunch(watcher.AgentRelaunch) error { return nil }
func (planningLedger) ReportAgentEnd(watcher.AgentEnd, watcher.AgentRelaunchPlan) (bool, error) {
	return true, nil
}
