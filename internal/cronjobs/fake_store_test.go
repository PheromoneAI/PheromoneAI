package cronjobs

import (
	"context"
	"sync"
)

// fakeStore is a programmable in-memory cronjobs.Store for unit-testing task
// logic without a live database. Each method records its call args and returns
// the configured result. Field access is mutex-guarded so concurrent tests
// (leader mutual-exclusion) do not race on the counters.
type fakeStore struct {
	mu sync.Mutex

	resetStaleSeconds []float64
	resetStaleResult  []string
	resetStaleErr     error

	purgeableAgentsDays   []int32
	purgeableAgentsResult []string
	purgeableAgentsErr    error

	purgeAgentIDs    []string
	purgeAgentResult PurgeAgentResult
	purgeAgentErr    error

	purgeTeamsDays   []int32
	purgeTeamsResult []string
	purgeTeamsErr    error

	pruneByCountMax    []int32
	pruneByCountResult []int64
	pruneByCountErr    error

	pruneByAgeCalls  []pruneByAgeCall
	pruneByAgeResult []int64
	pruneByAgeErr    error

	pruneExpiredResult []int64
	pruneExpiredErr    error

	deleteMemoriesIDs    [][]int64
	deleteMemoriesIDsErr error

	distinctUserAgentResult []UserAgent
	distinctUserAgentErr    error

	factPairsByUserAgent map[string][]FactPair // key = uid+"\x00"+agentID
	factPairsErr         error

	deletedMemoryIDs []int64

	shareLinksDays   []int32
	shareLinksResult []string
	shareLinksErr    error

	staleA2ASessionsResult []string
	staleA2ASessionsErr    error

	deletedCheckpoints  []string
	deleteCheckpointErr error
}

type pruneByAgeCall struct {
	MinConfidence float64
	AgeDays       int32
}

func (f *fakeStore) ResetStaleRunningRuns(_ context.Context, seconds float64) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resetStaleSeconds = append(f.resetStaleSeconds, seconds)
	return f.resetStaleResult, f.resetStaleErr
}

func (f *fakeStore) SelectPurgeableAgents(_ context.Context, days, _ int32) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purgeableAgentsDays = append(f.purgeableAgentsDays, days)
	return f.purgeableAgentsResult, f.purgeableAgentsErr
}

func (f *fakeStore) PurgeAgent(_ context.Context, agentID string) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purgeAgentIDs = append(f.purgeAgentIDs, agentID)
	return f.purgeAgentResult.PurgedRuns, f.purgeAgentResult.PurgedMemories, f.purgeAgentErr
}

func (f *fakeStore) PurgeSoftDeletedTeams(_ context.Context, days int32) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purgeTeamsDays = append(f.purgeTeamsDays, days)
	return f.purgeTeamsResult, f.purgeTeamsErr
}

func (f *fakeStore) PruneFactsByCount(_ context.Context, max int32) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneByCountMax = append(f.pruneByCountMax, max)
	return f.pruneByCountResult, f.pruneByCountErr
}

func (f *fakeStore) PruneFactsByAge(_ context.Context, minConf float64, ageDays int32) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneByAgeCalls = append(f.pruneByAgeCalls, pruneByAgeCall{minConf, ageDays})
	return f.pruneByAgeResult, f.pruneByAgeErr
}

func (f *fakeStore) PruneExpiredMemories(_ context.Context) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pruneExpiredResult, f.pruneExpiredErr
}

func (f *fakeStore) DeleteMemoriesByIDs(_ context.Context, ids []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteMemoriesIDs = append(f.deleteMemoriesIDs, ids)
	return f.deleteMemoriesIDsErr
}

func (f *fakeStore) SelectDistinctFactUserAgent(_ context.Context) ([]UserAgent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.distinctUserAgentResult, f.distinctUserAgentErr
}

func (f *fakeStore) SelectFactPairsForDedup(_ context.Context, uid, agentID string) ([]FactPair, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factPairsErr != nil {
		return nil, f.factPairsErr
	}
	return f.factPairsByUserAgent[uid+"\x00"+agentID], nil
}

func (f *fakeStore) DeleteMemory(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedMemoryIDs = append(f.deletedMemoryIDs, id)
	return nil
}

func (f *fakeStore) PurgeExpiredShareLinks(_ context.Context, days int32) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shareLinksDays = append(f.shareLinksDays, days)
	return f.shareLinksResult, f.shareLinksErr
}

func (f *fakeStore) SelectStaleA2ASessions(_ context.Context, _, _ int32) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.staleA2ASessionsResult, f.staleA2ASessionsErr
}

func (f *fakeStore) DeleteCheckpoint(_ context.Context, threadID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedCheckpoints = append(f.deletedCheckpoints, threadID)
	return f.deleteCheckpointErr
}

// Compile-time check that fakeStore satisfies Store.
var _ Store = (*fakeStore)(nil)
