package credentials

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// fakeStore is an in-memory credentials.Store for unit tests.
type fakeStore struct {
	mu       sync.Mutex
	bearers  map[string]BearerRow // tokenHash → row
	aksk     map[string]AKSKRow   // accessKey → row
	agentAK  map[string]string    // agentID → accessKey
	statuses map[string]fakeAgentStatus
	revoked  map[string]bool // tokenID → revoked
	lastUsed map[string]int  // tokenID → flush count
	firstPub map[string]bool // agentID → already issued
}

type fakeAgentStatus struct {
	status  string
	deleted bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		bearers:  make(map[string]BearerRow),
		aksk:     make(map[string]AKSKRow),
		agentAK:  make(map[string]string),
		statuses: make(map[string]fakeAgentStatus),
		revoked:  make(map[string]bool),
		lastUsed: make(map[string]int),
		firstPub: make(map[string]bool),
	}
}

func (s *fakeStore) seedBearer(b BearerRow, tokenHash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bearers[tokenHash] = b
}

func (s *fakeStore) seedAKSK(a AKSKRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aksk[a.AccessKey] = a
	s.agentAK[a.AgentID] = a.AccessKey
}

func (s *fakeStore) seedStatus(agentID, status string, deleted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses[agentID] = fakeAgentStatus{status: status, deleted: deleted}
}

func (s *fakeStore) IssueFirstPublish(_ context.Context, _ pgx.Tx, agentID string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.firstPub[agentID] {
		return "", "", nil
	}
	s.firstPub[agentID] = true
	return "sk-seed", "agt-seed", nil
}

func (s *fakeStore) CreateBearer(_ context.Context, p CreateBearerParams) (string, BearerRow, error) {
	return "", BearerRow{}, nil
}

func (s *fakeStore) ListTokens(_ context.Context, _ string) ([]BearerRow, *AKSKRow, error) {
	return nil, nil, nil
}

func (s *fakeStore) RevokeToken(_ context.Context, _, tokenID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoked[tokenID] = true
	return nil
}

func (s *fakeStore) GetAKSK(_ context.Context, agentID string) (AKSKRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ak, ok := s.agentAK[agentID]
	if !ok {
		return AKSKRow{}, ErrAKSKNotFound
	}
	return s.aksk[ak], nil
}

func (s *fakeStore) ResetAKSK(_ context.Context, _ string) (string, string, error) {
	return "", "", nil
}

func (s *fakeStore) GetBearerByHash(_ context.Context, tokenHash string) (BearerRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.bearers[tokenHash]
	if !ok || s.revoked[row.ID] {
		return BearerRow{}, ErrBearerNotFound
	}
	if row.ExpiresAt != nil && row.ExpiresAt.Before(time.Now()) {
		return BearerRow{}, ErrBearerNotFound
	}
	return row, nil
}

func (s *fakeStore) GetAKSKByAccessKey(_ context.Context, accessKey string) (AKSKRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.aksk[accessKey]
	if !ok {
		return AKSKRow{}, ErrAKSKNotFound
	}
	return row, nil
}

func (s *fakeStore) GetAgentStatus(_ context.Context, agentID string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.statuses[agentID]
	if !ok {
		return "", false, ErrAgentNotFound
	}
	return st.status, st.deleted, nil
}

func (s *fakeStore) BatchUpdateLastUsedAt(_ context.Context, tokenIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range tokenIDs {
		s.lastUsed[id]++
	}
	return nil
}
