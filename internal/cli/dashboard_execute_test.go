package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/fsutil"
	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

type recordingDashboardAPI struct {
	transitions map[int][]tui.ItemState
	writerItems []int
	flushes     []int
}

func newRecordingDashboardAPI() *recordingDashboardAPI {
	return &recordingDashboardAPI{
		transitions: make(map[int][]tui.ItemState),
	}
}

func (a *recordingDashboardAPI) Writer(item int) io.Writer {
	a.writerItems = append(a.writerItems, item)
	return io.Discard
}

func (a *recordingDashboardAPI) Flush(item int) {
	a.flushes = append(a.flushes, item)
}

func (a *recordingDashboardAPI) Log(int, string, ...any) {}

func (a *recordingDashboardAPI) SetState(item int, itemState tui.ItemState) {
	a.transitions[item] = append(a.transitions[item], itemState)
}

func (a *recordingDashboardAPI) RunInteractive(
	context.Context,
	int,
	*exec.Cmd,
) error {
	return nil
}

func TestExecuteDashboardOperationsUpdatesAllMappedItems(t *testing.T) {
	inventory := newDashboardInventory()
	inventory.appendApp(
		"app",
		[]tui.PlanItem{
			{Kind: tui.ItemPackage, Name: "shared"},
			{Kind: tui.ItemPackage, Name: "shared"},
			{Kind: tui.ItemPackage, Name: "observed"},
			{Kind: tui.ItemConfig, Target: "/config"},
		},
		[]dashboardItemRef{
			{key: packageDashboardItemKey("brew", "shared")},
			{key: packageDashboardItemKey("brew", "shared")},
			{key: packageDashboardItemKey("brew", "observed")},
			{key: ruleDashboardItemKey("rule")},
		},
	)
	inventory.rebuildItemIndex()
	api := newRecordingDashboardAPI()
	operations := []planner.Operation{
		{
			Kind:    planner.PackageInstall,
			Manager: "brew",
			Package: "shared",
		},
		{
			Kind:    planner.PackageObserve,
			Manager: "brew",
			Package: "observed",
		},
		{
			Kind: planner.Deploy,
			Rule: "rule",
		},
	}
	var executed []planner.Kind
	err := executeDashboardOperations(
		context.Background(),
		inventory,
		operations,
		api,
		func(
			_ context.Context,
			operation planner.Operation,
			_ io.Writer,
			_ interactiveHookFunc,
		) error {
			executed = append(executed, operation.Kind)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("execute dashboard operations: %v", err)
	}
	if want := []planner.Kind{
		planner.PackageInstall,
		planner.PackageObserve,
		planner.Deploy,
	}; !reflect.DeepEqual(executed, want) {
		t.Fatalf("executed operations = %v, want %v", executed, want)
	}
	wantTransitions := map[int][]tui.ItemState{
		0: {tui.ItemRunning, tui.ItemReady},
		1: {tui.ItemRunning, tui.ItemReady},
		3: {tui.ItemRunning, tui.ItemReady},
	}
	if !reflect.DeepEqual(api.transitions, wantTransitions) {
		t.Fatalf("state transitions = %#v, want %#v", api.transitions, wantTransitions)
	}
	if want := []int{0, 2, 3}; !reflect.DeepEqual(api.writerItems, want) {
		t.Fatalf("writer items = %v, want %v", api.writerItems, want)
	}
	if want := []int{0, 2, 3}; !reflect.DeepEqual(api.flushes, want) {
		t.Fatalf("flush items = %v, want %v", api.flushes, want)
	}
}

func TestExecuteDashboardOperationsStopsAndMarksAllItemsFailed(t *testing.T) {
	inventory := newDashboardInventory()
	inventory.appendApp(
		"app",
		[]tui.PlanItem{
			{Kind: tui.ItemPackage, Name: "shared"},
			{Kind: tui.ItemPackage, Name: "shared"},
			{Kind: tui.ItemConfig, Target: "/config"},
		},
		[]dashboardItemRef{
			{key: packageDashboardItemKey("brew", "shared")},
			{key: packageDashboardItemKey("brew", "shared")},
			{key: ruleDashboardItemKey("rule")},
		},
	)
	inventory.rebuildItemIndex()
	api := newRecordingDashboardAPI()
	runErr := errors.New("install failed")
	executions := 0
	err := executeDashboardOperations(
		context.Background(),
		inventory,
		[]planner.Operation{
			{
				Kind:    planner.PackageInstall,
				Manager: "brew",
				Package: "shared",
			},
			{Kind: planner.Deploy, Rule: "rule"},
		},
		api,
		func(
			_ context.Context,
			_ planner.Operation,
			_ io.Writer,
			_ interactiveHookFunc,
		) error {
			executions++
			return runErr
		},
	)
	if !errors.Is(err, runErr) {
		t.Fatalf("execute error = %v, want %v", err, runErr)
	}
	if executions != 1 {
		t.Fatalf("execution count = %d, want 1", executions)
	}
	wantTransitions := map[int][]tui.ItemState{
		0: {tui.ItemRunning, tui.ItemFailed},
		1: {tui.ItemRunning, tui.ItemFailed},
	}
	if !reflect.DeepEqual(api.transitions, wantTransitions) {
		t.Fatalf("state transitions = %#v, want %#v", api.transitions, wantTransitions)
	}
}

func TestRecoverDashboardEncryptionUpdatesRecoveryItem(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("recovered"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest, err := fsutil.Digest(target)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(filepath.Join(root, ".dotkit", ".state"))
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := state.Checkpoint{
		Operation: "encrypt",
		Target:    target,
		Temp:      target + ".tmp",
		NewDigest: digest,
	}
	if err := store.WriteCheckpoint(checkpoint); err != nil {
		t.Fatal(err)
	}
	runner := &App{}
	cfg := &config.Config{Root: root}
	crypt := runner.newCryptoManager(cfg, store, nil, nil)
	api := newRecordingDashboardAPI()
	if err := runner.recoverDashboardEncryption(
		context.Background(),
		cfg,
		store,
		crypt,
		&checkpoint,
		2,
		api,
	); err != nil {
		t.Fatalf("recover dashboard encryption: %v", err)
	}
	wantTransitions := map[int][]tui.ItemState{
		2: {tui.ItemRunning, tui.ItemReady},
	}
	if !reflect.DeepEqual(api.transitions, wantTransitions) {
		t.Fatalf("recovery transitions = %#v, want %#v", api.transitions, wantTransitions)
	}
	if current, err := store.ReadCheckpoint(); err != nil || current != nil {
		t.Fatalf("checkpoint after recovery = %#v, err=%v", current, err)
	}
}

func TestRecoverDashboardEncryptionMarksFailure(t *testing.T) {
	root := t.TempDir()
	store, err := state.Open(filepath.Join(root, ".dotkit", ".state"))
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := state.Checkpoint{
		Operation: "encrypt",
		Target:    filepath.Join(root, "missing-target"),
		Temp:      filepath.Join(root, "missing-temp"),
		NewDigest: "unexpected",
	}
	if err := store.WriteCheckpoint(checkpoint); err != nil {
		t.Fatal(err)
	}
	runner := &App{}
	cfg := &config.Config{Root: root}
	crypt := runner.newCryptoManager(cfg, store, nil, nil)
	api := newRecordingDashboardAPI()
	if err := runner.recoverDashboardEncryption(
		context.Background(),
		cfg,
		store,
		crypt,
		&checkpoint,
		1,
		api,
	); err == nil {
		t.Fatal("uncertain checkpoint recovery succeeded")
	}
	wantTransitions := map[int][]tui.ItemState{
		1: {tui.ItemRunning, tui.ItemFailed},
	}
	if !reflect.DeepEqual(api.transitions, wantTransitions) {
		t.Fatalf("recovery transitions = %#v, want %#v", api.transitions, wantTransitions)
	}
}
