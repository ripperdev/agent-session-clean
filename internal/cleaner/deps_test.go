package cleaner

import "testing"

func replaceCleanerDependency[T any](t *testing.T, target *T, replacement T) {
	t.Helper()
	original := *target
	*target = replacement
	t.Cleanup(func() {
		*target = original
	})
}
