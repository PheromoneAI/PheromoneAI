package agent

import (
	"errors"
	"testing"
)

func TestCanTransition_LegalTransitions(t *testing.T) {
	cases := []struct {
		from   string
		action string
		want   string
	}{
		{StatusDraft, ActionPublish, StatusPublished},
		{StatusPublished, ActionDisable, StatusDisabled},
		{StatusDisabled, ActionPublish, StatusPublished},
		{StatusDraft, ActionArchive, StatusArchived},
		{StatusPublished, ActionArchive, StatusArchived},
		{StatusDisabled, ActionArchive, StatusArchived},
		{StatusArchived, ActionRestore, StatusDraft},
	}
	for _, c := range cases {
		got, err := CanTransition(c.from, c.action)
		if err != nil {
			t.Errorf("CanTransition(%q,%q) unexpected error: %v", c.from, c.action, err)
			continue
		}
		if got != c.want {
			t.Errorf("CanTransition(%q,%q) = %q, want %q", c.from, c.action, got, c.want)
		}
	}
}

func TestCanTransition_IllegalTransitions(t *testing.T) {
	cases := []struct {
		from   string
		action string
	}{
		// archived cannot publish directly (must restore → draft first)
		{StatusArchived, ActionPublish},
		// draft cannot disable (nothing to disable)
		{StatusDraft, ActionDisable},
		// published cannot restore (not archived)
		{StatusPublished, ActionRestore},
		{StatusDraft, ActionRestore},
		{StatusDisabled, ActionRestore},
	}
	for _, c := range cases {
		_, err := CanTransition(c.from, c.action)
		if !errors.Is(err, ErrInvalidStatusTransition) {
			t.Errorf("CanTransition(%q,%q) expected ErrInvalidStatusTransition, got %v", c.from, c.action, err)
		}
	}
}

func TestCanTransition_ErrorCarriesCurrentAndAction(t *testing.T) {
	_, err := CanTransition(StatusArchived, ActionPublish)
	if err == nil {
		t.Fatal("expected error for archived→publish")
	}
	var le *TransitionError
	if !errors.As(err, &le) {
		t.Fatalf("expected *TransitionError, got %T", err)
	}
	if le.CurrentStatus != StatusArchived {
		t.Errorf("CurrentStatus = %q, want %q", le.CurrentStatus, StatusArchived)
	}
	if le.RequestedAction != ActionPublish {
		t.Errorf("RequestedAction = %q, want %q", le.RequestedAction, ActionPublish)
	}
	if le.Error() == "" {
		t.Error("error message should be non-empty and mention the states")
	}
}

func TestCanTransition_UnknownAction(t *testing.T) {
	if _, err := CanTransition(StatusDraft, "bogus"); !errors.Is(err, ErrInvalidStatusTransition) {
		t.Errorf("unknown action should yield ErrInvalidStatusTransition, got %v", err)
	}
}

func TestCanTransition_UnknownStatus(t *testing.T) {
	if _, err := CanTransition("bogus", ActionPublish); !errors.Is(err, ErrInvalidStatusTransition) {
		t.Errorf("unknown status should yield ErrInvalidStatusTransition, got %v", err)
	}
}
