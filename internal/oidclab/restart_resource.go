package oidclab

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const RestartResourceCommand = "restart-resource-child"

const (
	replicaA = "replica-a"
	replicaB = "replica-b"
)

type ResourceBoot struct {
	Instance  string    `json:"instance_id"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at_utc"`
	Replica   string    `json:"replica_id,omitempty"`
}

type resourceRequest struct {
	Op, Provider, Realm, Cohort string
	Token                       string
	ProbeID                     int
	SessionRun                  string
	RecordedAt                  time.Time
}

type replicaDelivery struct {
	Received time.Time  `json:"delivery_received_at_utc"`
	Visible  *time.Time `json:"local_invalidation_visible_at_utc,omitempty"`
}

type resourceReply struct {
	Boot       *ResourceBoot
	ReadyAt    *time.Time
	Delivery   *replicaDelivery
	Decision   Decision
	DecisionAt time.Time
	Problem    string
}

type restartResource struct {
	db       *pgxpool.Pool
	verifier verifier
	sessions map[sessionKey]storedSession
	cohort   string
	replica  string
}

// ServeRestartResource runs only in the re-executed CLI. The private pipes
// carry requests and replies. The child owns validation and its effect writes.
func ServeRestartResource(ctx context.Context, dbURL, replica string, input io.Reader, output io.Writer) error {
	if replica != "" && replica != replicaA && replica != replicaB {
		return errors.New("unknown resource replica")
	}
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return errors.New("resource database configuration unavailable")
	}
	defer db.Close()
	resource := restartResource{db: db, replica: replica}
	in, out := json.NewDecoder(input), json.NewEncoder(output)
	if err := out.Encode(resourceReply{Boot: &ResourceBoot{Instance: rand.Text(), PID: os.Getpid(), StartedAt: time.Now().UTC(), Replica: replica}}); err != nil {
		return errors.New("could not acknowledge resource process boot")
	}
	for {
		var req resourceRequest
		if err := in.Decode(&req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return errors.New("invalid private resource request")
		}
		call, cancel := context.WithTimeout(ctx, requestTimeout)
		var reply resourceReply
		switch req.Op {
		case "recover":
			reply = resource.recover(call, req)
		case "propagate":
			reply = resource.propagate(call, req)
		case "probe":
			reply = resource.probe(call, req)
		default:
			reply.Problem = "unknown private resource operation"
		}
		cancel()
		if err := out.Encode(reply); err != nil {
			return errors.New("could not send private resource reply")
		}
	}
}

func (s *restartResource) recover(ctx context.Context, req resourceRequest) resourceReply {
	s.sessions = nil
	p, err := newProvider(req.Provider)
	if err != nil {
		return resourceReply{Problem: "resource issuer unavailable during recovery"}
	}
	defer p.client.CloseIdleConnections()
	v, err := p.verifier(ctx, fixture{realm: req.Realm})
	if err != nil {
		return resourceReply{Problem: "resource signing keys unavailable during recovery"}
	}
	entries, err := (restartStore{db: s.db, cohort: req.Cohort}).load(ctx, v.issuer)
	if err != nil {
		return resourceReply{Problem: "complete durable session state unavailable during recovery"}
	}
	s.verifier, s.sessions, s.cohort = v, entries, req.Cohort
	return resourceReply{ReadyAt: utcNow()}
}

func (s *restartResource) propagate(ctx context.Context, req resourceRequest) resourceReply {
	reply := resourceReply{Delivery: &replicaDelivery{Received: time.Now().UTC()}}
	if s.replica == "" || s.sessions == nil {
		reply.Problem = "replica was unavailable at delivery"
		return reply
	}
	stored, err := (restartStore{db: s.db, cohort: s.cohort}).load(ctx, s.verifier.issuer)
	if err != nil || !installCommittedSession(s.sessions, stored, req.SessionRun, req.RecordedAt) {
		s.sessions = nil
		reply.Problem = "replica could not confirm the notified durable invalidation"
		return reply
	}
	reply.Delivery.Visible = utcNow()
	return reply
}

func installCommittedSession(local, stored map[sessionKey]storedSession, run string, recorded time.Time) bool {
	if recorded.IsZero() {
		return false
	}
	for key, row := range stored {
		current, enrolled := local[key]
		if enrolled && row.run == run && current.run == run && row.invalidated.Equal(recorded) {
			local[key] = row
			return true
		}
	}
	return false
}

func (s restartResource) probe(ctx context.Context, req resourceRequest) resourceReply {
	now := time.Now().UTC()
	if s.sessions == nil {
		return resourceReply{Decision: Decision{Outcome: unavailable, Reason: "session_recovery_unavailable"}, DecisionAt: now}
	}
	claims, decision := s.verifier.verify(req.Token, now)
	if decision.Outcome != allowed {
		return resourceReply{Decision: decision, DecisionAt: now}
	}
	session, enrolled := s.sessions[keyForAccess(claims)]
	if !enrolled {
		return resourceReply{Decision: Decision{Outcome: unavailable, Reason: "local_session_state_missing"}, DecisionAt: now}
	}
	if !session.invalidated.IsZero() {
		return resourceReply{Decision: Decision{Outcome: denied, Reason: "durable_session_invalidated"}, DecisionAt: now}
	}
	reply := resourceReply{Decision: Decision{Outcome: allowed, Reason: "signature_and_restored_session_valid"}, DecisionAt: now}
	if err := apply(ctx, s.db, replicaRun(session.run, s.replica), sessionOffline, req.ProbeID); err != nil {
		reply.Problem = "resource write did not acknowledge a new effect"
	}
	return reply
}

func replicaRun(run, replica string) string {
	if replica == "" {
		return run
	}
	return run + "-" + replica
}

type resourceProcess struct {
	command *exec.Cmd
	input   *json.Encoder
	output  *json.Decoder
	boot    ResourceBoot
}

func startResource(ctx context.Context, dbURL, replica string) (*resourceProcess, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, errors.New("could not locate the resource executable")
	}
	args := []string{RestartResourceCommand}
	if replica != "" {
		args = append(args, replica)
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = []string{"DUSKLINE_DATABASE_URL=" + dbURL}
	if systemRoot, present := os.LookupEnv("SystemRoot"); present {
		cmd.Env = append(cmd.Env, "SystemRoot="+systemRoot)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errors.New("could not open the resource output pipe")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = stdout.Close()
		return nil, errors.New("could not open the resource input pipe")
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		_ = stdin.Close()
		return nil, errors.New("could not launch the resource executable")
	}
	process := &resourceProcess{command: cmd, input: json.NewEncoder(stdin), output: json.NewDecoder(stdout)}
	reply, err := process.exchange(ctx, nil)
	if err != nil || reply.Boot == nil || reply.Boot.PID != cmd.Process.Pid || reply.Boot.Instance == "" || reply.Boot.Replica != replica {
		_ = process.stop()
		return nil, errors.New("could not confirm fresh resource process boot")
	}
	process.boot = *reply.Boot
	return process, nil
}

func (p *resourceProcess) exchange(ctx context.Context, request *resourceRequest) (resourceReply, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	watchdog := context.AfterFunc(ctx, func() { _ = p.command.Process.Kill() })
	defer watchdog()
	var reply resourceReply
	if request != nil {
		if err := p.input.Encode(request); err != nil {
			return reply, errors.New("private resource request unavailable")
		}
	}
	if err := p.output.Decode(&reply); err != nil {
		return resourceReply{}, errors.New("private resource reply unavailable")
	}
	return reply, nil
}

func (p *resourceProcess) stop() error {
	if p.command.ProcessState != nil {
		return nil
	}
	killErr := p.command.Process.Kill()
	waitErr := p.command.Wait()
	var exited *exec.ExitError
	if killErr != nil || !errors.As(waitErr, &exited) {
		return errors.New("could not confirm termination of the original resource process")
	}
	return nil
}
