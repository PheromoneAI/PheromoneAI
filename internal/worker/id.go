package worker

import (
	"fmt"
	"os"
)

// WorkerID generates a globally-unique worker identifier. In K8s the HOSTNAME
// env is the Pod name (unique within the cluster, never rescheduled to a
// same-named pod simultaneously); elsewhere it falls back to hostname-pid, which
// is unique within one host and a reasonable stand-in for local dev / VMs.
//
// The id is stamped onto runs.worker_id by FetchAndLock and used by
// BatchHeartbeat to scope the heartbeat refresh. It is generated once at main
// startup and reused for the process lifetime.
func WorkerID() string {
	if h := os.Getenv("HOSTNAME"); h != "" {
		return h
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}
