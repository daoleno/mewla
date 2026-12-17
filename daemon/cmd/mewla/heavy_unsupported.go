//go:build !linux && !darwin

package main

// Where the machine cannot be measured (mewla heavy is Linux and macOS), a
// reading is unknown and a job is admitted as it was without admission.
func readHeavyMachine() heavyMachine { return heavyMachine{} }
func heavyProcTable() []heavyProc    { return nil }
