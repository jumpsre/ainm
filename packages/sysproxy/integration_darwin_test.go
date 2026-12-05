//go:build darwin && sysproxy

package sysproxy

import "testing"

func TestNetworkSetupMissingTool(t *testing.T) {
	serializeTest(t)
	records := baseline(t)
	t.Run("missing-tool", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if err := Apply(t.Context(), records); err == nil {
			t.Fatal("apply succeeded without networksetup")
		}
	})
	for _, r := range records {
		assertOriginal(t, t.Context(), r)
	}
}
func TestMissingService(t *testing.T) {
	serializeTest(t)
	records := baseline(t)
	r := records[0]
	r.Target = "AINM test missing network service"
	if s, err := Restore(t.Context(), r); err != nil || s != Missing {
		t.Fatal(s, err)
	}
	for _, original := range records {
		assertOriginal(t, t.Context(), original)
	}
}
