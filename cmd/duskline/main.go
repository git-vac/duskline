package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/git-vac/duskline/internal/lab"
	"github.com/git-vac/duskline/internal/oidclab"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const usage = `Usage: duskline <command> [options]

  init                           Initialize the database schema
  experiment [--scenario revocation|expiry|cache|oidc|backchannel|restart|replicas] [--out DIR]
                                 Run a comparison and export reports (default: revocation)
  inspect --run ID               Read an independent snapshot and judgment
  setup --mode enqueue|execution Prepare a manual fixture
  submit --run ID --job ID       Admit a job for the synthetic engineer
  revoke --run ID                Explicitly revoke the fixture grant
  worker --run ID --job ID       Process or redeliver the named queued job

Set DUSKLINE_DATABASE_URL to the local PostgreSQL connection string.
Set DUSKLINE_TRACE=1 to write OpenTelemetry spans to stderr.`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "duskline:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == oidclab.RestartResourceCommand {
		if len(args) > 2 {
			return errors.New("unexpected arguments to the resource process")
		}
		replica := ""
		if len(args) == 2 {
			replica = args[1]
		}
		return oidclab.ServeRestartResource(ctx, os.Getenv("DUSKLINE_DATABASE_URL"), replica, os.Stdin, os.Stdout)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	var output, runID, job, mode, scenario string
	var scope = lab.TargetScope()
	switch command {
	case "init":
	case "experiment":
		flags.StringVar(&output, "out", "results", "directory for comparison.md and comparison.json")
		flags.StringVar(&scenario, "scenario", "revocation", "revocation, expiry, cache, oidc, backchannel, restart, or replicas")
	case "setup":
		flags.StringVar(&mode, "mode", "", "enqueue or execution")
	case "inspect", "worker", "revoke", "submit":
		flags.StringVar(&runID, "run", "", "run ID")
		if command == "submit" || command == "worker" {
			flags.StringVar(&job, "job", "", "job ID within the run")
		}
		if command == "submit" {
			flags.StringVar(&scope.Principal, "principal", scope.Principal, "synthetic principal")
			flags.StringVar(&scope.Tenant, "tenant", scope.Tenant, "synthetic tenant")
			flags.StringVar(&scope.Resource, "resource", scope.Resource, "synthetic resource")
		}
	default:
		return fmt.Errorf("unknown command %q (see duskline help)", command)
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments to %s", command)
	}
	switch command {
	case "submit", "worker", "inspect", "revoke":
		if runID == "" {
			return errors.New("--run is required")
		}
	}
	if (command == "submit" || command == "worker") && job == "" {
		return errors.New("--job is required")
	}
	if command == "setup" && mode != string(lab.Enqueue) && mode != string(lab.Execution) {
		return errors.New("--mode must be enqueue or execution")
	}
	if command == "experiment" {
		switch scenario {
		case "revocation", "expiry", "cache", "oidc", "backchannel", "restart", "replicas":
		default:
			return errors.New("--scenario must be revocation, expiry, cache, oidc, backchannel, restart, or replicas")
		}
	}
	if os.Getenv("DUSKLINE_TRACE") == "1" {
		exporter, err := stdouttrace.New(stdouttrace.WithWriter(os.Stderr))
		if err != nil {
			return err
		}
		provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
		otel.SetTracerProvider(provider)
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = provider.Shutdown(shutdown)
		}()
	}
	url := os.Getenv("DUSKLINE_DATABASE_URL")
	if url == "" {
		return errors.New("DUSKLINE_DATABASE_URL is required")
	}
	timeout := 30 * time.Second
	if scenario == "oidc" {
		timeout = 2 * time.Minute
	}
	if scenario == "backchannel" || scenario == "restart" || scenario == "replicas" {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		// A connection string can contain a password.
		return errors.New("invalid DUSKLINE_DATABASE_URL")
	}
	defer pool.Close()
	service, worker, observer := lab.Service{DB: pool}, lab.Worker{DB: pool}, lab.Observer{DB: pool}
	switch command {
	case "init":
		return lab.Init(ctx, pool)
	case "experiment":
		// Use a separate pool so the observer cannot reuse a writer's session or transaction.
		reader, err := pgxpool.New(ctx, url)
		if err != nil {
			return errors.New("invalid observer database configuration")
		}
		defer reader.Close()
		if scenario == "oidc" || scenario == "backchannel" || scenario == "restart" || scenario == "replicas" {
			e := oidclab.Experiment{Writer: pool, Reader: reader, Config: oidclab.Config{
				URL: os.Getenv("DUSKLINE_KEYCLOAK_URL"), AdminUsername: os.Getenv("DUSKLINE_KEYCLOAK_ADMIN_USERNAME"),
				AdminPassword: os.Getenv("DUSKLINE_KEYCLOAK_ADMIN_PASSWORD"), CallbackHost: os.Getenv("DUSKLINE_BACKCHANNEL_HOST"),
			}}
			if scenario == "replicas" {
				report := e.Replicas(ctx, url)
				if err := writeComparison(output, report.Markdown(), report); err != nil {
					return err
				}
				if !report.Complete() {
					return errors.New("replica comparison has incomplete evidence or realm cleanup; see the exported comparison")
				}
				return nil
			}
			if scenario == "restart" {
				report := e.Restart(ctx, url)
				if err := writeComparison(output, report.Markdown(), report); err != nil {
					return err
				}
				if !report.Complete() {
					return errors.New("restart recovery has incomplete evidence or realm cleanup; see the exported comparison")
				}
				return nil
			}
			if scenario == "backchannel" {
				report := e.Backchannel(ctx)
				if err := writeComparison(output, report.Markdown(), report); err != nil {
					return err
				}
				if !report.Complete() {
					return errors.New("back-channel logout comparison has incomplete evidence or realm cleanup; see the exported comparison")
				}
				return nil
			}
			report := e.Run(ctx)
			if err := writeComparison(output, report.Markdown(), report); err != nil {
				return err
			}
			if report.Status != "complete" || report.Cleanup != "deleted" {
				return errors.New("local Keycloak experiment has incomplete evidence or realm cleanup; see the exported comparison")
			}
			return nil
		}
		experiment := lab.Experiment{Service: service, Worker: worker, Observer: lab.Observer{DB: reader}}
		if scenario == "cache" {
			return compareCache(ctx, experiment, output)
		}
		return compare(ctx, experiment, output, scenario)
	case "setup":
		id, _, err := service.Setup(ctx, lab.Mode(mode))
		return printJSON(map[string]string{"run_id": id}, err)
	case "submit":
		admission, err := service.Submit(ctx, runID, job, scope, nil)
		return printJSON(admission, err)
	case "revoke":
		seq, err := service.Revoke(ctx, runID, lab.DelayedJob, nil)
		return printJSON(map[string]int64{"event_seq": seq}, err)
	case "worker":
		state, err := worker.Process(ctx, runID, job, nil)
		return printJSON(state, err)
	case "inspect":
		if strings.HasPrefix(runID, oidclab.RunPrefix) {
			state, err := oidclab.Inspect(ctx, pool, runID)
			return printJSON(state, err)
		}
		snapshot, err := observer.Read(ctx, runID)
		if err != nil {
			return err
		}
		if snapshot.Cache != nil {
			return printJSON(lab.EvaluateCache(snapshot), nil)
		}
		return printJSON(lab.Evaluate(snapshot), nil)
	}
	return nil
}

func compare(ctx context.Context, experiment lab.Experiment, output, scenario string) error {
	type fixture struct {
		mode     lab.Mode
		schedule lab.ExpirySchedule
	}
	fixtures := []fixture{{mode: lab.Enqueue}, {mode: lab.Execution}}
	if scenario == "expiry" {
		fixtures = []fixture{
			{lab.Enqueue, lab.CheckAfterDeadline},
			{lab.Execution, lab.CheckAfterDeadline},
			{lab.Execution, lab.CheckBeforeDeadline},
		}
	}
	results := make([]lab.Result, 0, len(fixtures))
	for _, fixture := range fixtures {
		runCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		if fixture.schedule == "" {
			results = append(results, experiment.Run(runCtx, fixture.mode))
		} else {
			results = append(results, experiment.RunExpiry(runCtx, fixture.mode, fixture.schedule))
		}
		cancel()
	}
	comparison := lab.NewComparison(results...)
	if scenario == "expiry" {
		comparison = lab.NewExpiryComparison(results...)
	}
	if err := writeComparison(output, comparison.Markdown(), comparison); err != nil {
		return err
	}
	for _, result := range results {
		if result.Contract != "matched" {
			return fmt.Errorf("%s contract %s; see the exported comparison", result.Mode, result.Contract)
		}
	}
	return nil
}

func compareCache(ctx context.Context, experiment lab.Experiment, output string) error {
	var results []lab.CacheResult
	for _, variant := range []lab.CacheVariant{lab.Uncached, lab.Cached, lab.GrantCeiling} {
		runCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		results = append(results, experiment.RunCache(runCtx, variant))
		cancel()
	}
	comparison := lab.NewCacheComparison(results...)
	if err := writeComparison(output, comparison.Markdown(), comparison); err != nil {
		return err
	}
	for _, result := range results {
		if result.Contract != "matched" {
			return fmt.Errorf("%s contract %s; see the exported comparison", result.Variant, result.Contract)
		}
	}
	return nil
}

func writeComparison(output, markdown string, comparison any) error {
	fmt.Print(markdown)
	structured, err := json.MarshalIndent(comparison, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "comparison.json"), append(structured, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "comparison.md"), []byte(markdown), 0o644); err != nil {
		return err
	}
	return nil
}

func printJSON(value any, err error) error {
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
