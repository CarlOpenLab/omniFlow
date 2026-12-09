package bridge

import "testing"

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := []Flow{{ID: 1, Method: "GET", URL: "https://x.test/a", Status: 200}}
	s, err := New(dir, func() []Flow { return want })
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Close()

	got, err := FetchFlows(dir)
	if err != nil {
		t.Fatalf("FetchFlows: %v", err)
	}
	if len(got) != 1 || got[0].URL != want[0].URL {
		t.Errorf("flows = %+v", got)
	}
}

func TestControlFileRemovedOnClose(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadControl(dir); err != nil {
		t.Fatalf("control file missing: %v", err)
	}
	s.Close()
	if _, err := ReadControl(dir); err == nil {
		t.Error("control file should be gone after Close")
	}
}

func TestFetchFlowsWithNoServer(t *testing.T) {
	if _, err := FetchFlows(t.TempDir()); err == nil {
		t.Error("expected an error when no app is running")
	}
}
