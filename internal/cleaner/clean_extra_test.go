package cleaner

import (
	"strings"
	"testing"

	"agent-session-clean/internal/catalog"
)

func TestCleanValidationBranches(t *testing.T) {
	result, err := Clean(catalog.Locations{}, nil, Options{}, nil)
	if err != nil || result.Sessions != 0 {
		t.Fatalf("empty Clean = %+v, %v", result, err)
	}

	for _, id := range []string{"", ".", "..", "bad/id"} {
		_, err := Clean(catalog.Locations{}, []catalog.Session{{
			Provider: catalog.ProviderCodex,
			ID:       id,
		}}, Options{}, nil)
		if err == nil || !strings.Contains(err.Error(), "无效的会话 ID") {
			t.Fatalf("Clean invalid ID %q error = %v", id, err)
		}
	}

	_, err = Clean(catalog.Locations{}, []catalog.Session{{
		Provider: catalog.Provider("unknown"),
		ID:       "valid",
	}}, Options{}, nil)
	if err == nil || !strings.Contains(err.Error(), "不支持的会话来源") {
		t.Fatalf("Clean unknown provider error = %v", err)
	}
}
