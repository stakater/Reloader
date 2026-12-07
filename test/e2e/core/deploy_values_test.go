package core

import "testing"

// A context that redeploys Reloader with one setting changed must keep the suite's other
// settings. Before, the env-vars context passed only reloadStrategy with --reset-values, so
// watchGlobally=false was dropped and every later core test ran against a cluster-wide Reloader.
func TestCoreDeployValuesKeepsBaseSettings(t *testing.T) {
	tests := []struct {
		name      string
		argo      bool
		overrides map[string]string
		want      map[string]string
	}{
		{
			name: "base",
			want: map[string]string{"reloader.reloadStrategy": "annotations", "reloader.watchGlobally": "false"},
		},
		{
			name:      "env-vars strategy keeps namespace scoping",
			overrides: map[string]string{"reloader.reloadStrategy": "env-vars"},
			want:      map[string]string{"reloader.reloadStrategy": "env-vars", "reloader.watchGlobally": "false"},
		},
		{
			name: "argo installed",
			argo: true,
			want: map[string]string{
				"reloader.reloadStrategy": "annotations", "reloader.watchGlobally": "false",
				"reloader.isArgoRollouts": "true",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := coreDeployValues(tt.argo, tt.overrides)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q (got %v)", k, got[k], v, got)
				}
			}
		})
	}
}
