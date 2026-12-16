package context

import "testing"

func TestTestcontainersModuleValidateAllowsEmptyTitleName(t *testing.T) {
	m := &TestcontainersModule{Name: "redis"}
	if err := m.Validate(); err != nil {
		t.Fatalf("expected empty TitleName to pass Validate() (matching Title() fallback), got %v", err)
	}
	if got := m.Title(); got != "Redis" {
		t.Fatalf("expected Title() fallback 'Redis', got %q", got)
	}
}
