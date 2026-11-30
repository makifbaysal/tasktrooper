package core

import (
	"strings"
	"testing"
)

func TestRemoteWorkspaceNoteTellsTheSessionToPushWhenNothingElseWill(t *testing.T) {
	note := RemoteWorkspaceNote("feature/tt-1", "")
	if !strings.Contains(note, "commit your changes and push `feature/tt-1`") {
		t.Fatalf("the session must be told to push itself:\n%s", note)
	}
	if strings.Contains(note, "TaskTrooper takes over") {
		t.Fatalf("an older runner's session must not be told the board pushes:\n%s", note)
	}
}

func TestRemoteWorkspaceNoteHandsThePushToTheBoard(t *testing.T) {
	note := RemoteWorkspaceNote("main", "feature/tt-1")
	for _, want := range []string{"currently on branch `main`", "onto `feature/tt-1`", "do not push"} {
		if !strings.Contains(note, want) {
			t.Fatalf("note lacks %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "push `main` to origin yourself") {
		t.Fatalf("the session must not be told to push:\n%s", note)
	}
}

func TestWithRemoteWorkspaceNoteLeavesAResumedPromptAlone(t *testing.T) {
	if got := WithRemoteWorkspaceNote("", "main", "feature/tt-1"); got != "" {
		t.Fatalf("a resumed session already holds the note, got %q", got)
	}
}
