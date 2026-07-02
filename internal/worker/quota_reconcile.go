package worker

import (
	"encoding/json"

	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
)

// appendQuotaWarnEvent appends a quota_warn run_event when the run's metadata
// carries soft-limit warn dimensions (set by the Gateway QuotaMiddleware when
// soft_limit=true and a dimension breached). The event payload records the
// breached dimensions; the spec's limit/observed fields are not in metadata
// (the middleware only stored dimensions), so they are omitted here. Returns
// collected unchanged when no warn is present.
//
// Seq follows the per-run monotonic counter the runner maintained: the new
// event is one past the last collected seq (or 0 when collected is empty).
func appendQuotaWarnEvent(collected []RunEventRecord, metadataJSON []byte) []RunEventRecord {
	dims := ratelimit.QuotaWarnDimensions(metadataJSON)
	if len(dims) == 0 {
		return collected
	}
	var nextSeq int64
	if n := len(collected); n > 0 {
		nextSeq = collected[n-1].Seq + 1
	}
	payload, _ := json.Marshal(map[string]any{
		"dimensions": dims,
		"reason":     "soft_limit_breach",
	})
	return append(collected, RunEventRecord{
		Seq:       nextSeq,
		EventType: "quota_warn",
		Payload:   payload,
	})
}
