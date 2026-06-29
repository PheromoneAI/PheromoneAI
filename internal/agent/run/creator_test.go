package run

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// fakeStore is an in-memory run.Store for creator/handler unit tests.
type fakeStore struct {
	created   []CreateRunInput     // captured inputs in order
	statuss   map[string]string    // run_id → status (for GetRunStatus)
	runs      map[string]RunResult // run_id → result (for GetRun)
	createErr error                // injected error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		statuss: map[string]string{},
		runs:    map[string]RunResult{},
	}
}

func (s *fakeStore) CreateRun(_ context.Context, in CreateRunInput) (RunResult, error) {
	if s.createErr != nil {
		return RunResult{}, s.createErr
	}
	s.created = append(s.created, in)
	res := RunResult{
		RunID:    "run-fixed",
		AgentID:  in.AgentID,
		ThreadID: in.ThreadID,
		Status:   StatusPending,
	}
	s.runs[res.RunID] = res
	s.statuss[res.RunID] = StatusPending
	return res, nil
}

func (s *fakeStore) GetRun(_ context.Context, _, runID string) (RunResult, error) {
	if r, ok := s.runs[runID]; ok {
		return r, nil
	}
	return RunResult{}, ErrRunNotFound
}

func (s *fakeStore) GetRunStatus(_ context.Context, _, runID string) (string, error) {
	if st, ok := s.statuss[runID]; ok {
		return st, nil
	}
	return "", ErrRunNotFound
}

func (s *fakeStore) GetRunAgentID(_ context.Context, runID string) (string, error) {
	if r, ok := s.runs[runID]; ok {
		return r.AgentID, nil
	}
	return "", ErrRunNotFound
}

func TestCreateRun_GeneratesThreadIDWhenEmpty(t *testing.T) {
	store := newFakeStore()
	svc := NewCreator(store, WithIDGen(func() (string, error) { return "abc123", nil }))

	res, err := svc.CreateRun(context.Background(), CreateRunInput{
		AgentID:    "agent-1",
		Input:      []Message{{Role: "user", Content: "hi"}},
		Source:     SourceAPI,
		ClientIP:   "1.2.3.4",
		ClientUA:   "test/1.0",
		AuthMethod: "bearer",
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if !strings.HasPrefix(res.ThreadID, "external-agent-1-") {
		t.Errorf("thread_id = %q, want prefix external-agent-1-", res.ThreadID)
	}
}

func TestCreateRun_PreservesProvidedThreadID(t *testing.T) {
	store := newFakeStore()
	svc := NewCreator(store)

	_, err := svc.CreateRun(context.Background(), CreateRunInput{
		AgentID:  "agent-1",
		ThreadID: "my-thread",
		Input:    []Message{{Role: "user", Content: "hi"}},
		Source:   SourceAPI,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if got := store.created[0].ThreadID; got != "my-thread" {
		t.Errorf("thread_id = %q, want my-thread", got)
	}
}

func TestCreateRun_GeneratesRunIDWithPrefix(t *testing.T) {
	store := newFakeStore()
	svc := NewCreator(store, WithIDGen(func() (string, error) { return "XYZ", nil }))

	_, err := svc.CreateRun(context.Background(), CreateRunInput{
		AgentID: "agent-1",
		Input:   []Message{{Role: "user", Content: "hi"}},
		Source:  SourceAPI,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if got := store.created[0].RunID; !strings.HasPrefix(got, "run-") {
		t.Errorf("run_id = %q, want prefix run-", got)
	}
}

func TestCreateRun_MetadataJSONFieldsComplete(t *testing.T) {
	store := newFakeStore()
	svc := NewCreator(store, WithIDGen(func() (string, error) { return "x", nil }))

	_, err := svc.CreateRun(context.Background(), CreateRunInput{
		AgentID:    "agent-1",
		Input:      []Message{{Role: "user", Content: "hi"}},
		Source:     SourceAPI,
		ClientIP:   "1.2.3.4",
		ClientUA:   "Python/requests/2.x",
		AuthMethod: "hmac",
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	var meta metadataJSON
	if err := json.Unmarshal(store.created[0].MetadataJSON, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if meta.Source != "api" {
		t.Errorf("metadata.source = %q, want api", meta.Source)
	}
	if meta.ClientIP != "1.2.3.4" {
		t.Errorf("metadata.client_ip = %q, want 1.2.3.4", meta.ClientIP)
	}
	if meta.ClientUA != "Python/requests/2.x" {
		t.Errorf("metadata.client_ua = %q, want Python/requests/2.x", meta.ClientUA)
	}
	if meta.AuthMethod != "hmac" {
		t.Errorf("metadata.auth_method = %q, want hmac", meta.AuthMethod)
	}
}

func TestCreateRun_PropagatesStoreError(t *testing.T) {
	store := newFakeStore()
	store.createErr = errors.New("boom")
	svc := NewCreator(store, WithIDGen(func() (string, error) { return "x", nil }))

	if _, err := svc.CreateRun(context.Background(), CreateRunInput{
		AgentID: "agent-1",
		Input:   []Message{{Role: "user", Content: "hi"}},
		Source:  SourceAPI,
	}); err == nil {
		t.Fatal("CreateRun: want error, got nil")
	}
}
