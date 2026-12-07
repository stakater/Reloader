package utils

import (
	"strings"
	"testing"
)

func TestGetImageRepository(t *testing.T) {
	tests := []struct {
		name     string
		image    string
		expected string
	}{
		{
			name:     "full image with tag",
			image:    "ghcr.io/stakater/reloader:v1.0.0",
			expected: "ghcr.io/stakater/reloader",
		},
		{
			name:     "image with latest tag",
			image:    "nginx:latest",
			expected: "nginx",
		},
		{
			name:     "image without tag",
			image:    "ghcr.io/stakater/reloader",
			expected: "ghcr.io/stakater/reloader",
		},
		{
			name:     "image with digest",
			image:    "nginx@sha256:abc123",
			expected: "nginx",
		},
		{
			name:     "full image with digest",
			image:    "ghcr.io/stakater/reloader@sha256:deadbeef",
			expected: "ghcr.io/stakater/reloader",
		},
		{
			name:     "simple image name",
			image:    "nginx",
			expected: "nginx",
		},
		{
			name:     "image with port in registry",
			image:    "localhost:5000/myimage:v1",
			expected: "localhost:5000/myimage",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := GetImageRepository(tt.image)
			if result != tt.expected {
				t.Errorf("GetImageRepository(%q) = %q, want %q", tt.image, result, tt.expected)
			}
		})
	}
}

func TestGetImageTag(t *testing.T) {
	tests := []struct {
		name     string
		image    string
		expected string
	}{
		{
			name:     "full image with tag",
			image:    "ghcr.io/stakater/reloader:v1.0.0",
			expected: "v1.0.0",
		},
		{
			name:     "image with latest tag",
			image:    "nginx:latest",
			expected: "latest",
		},
		{
			name:     "image without tag",
			image:    "ghcr.io/stakater/reloader",
			expected: "latest",
		},
		{
			name:     "simple image name",
			image:    "nginx",
			expected: "latest",
		},
		{
			name:     "image with port in registry",
			image:    "localhost:5000/myimage:v1",
			expected: "v1",
		},
		{
			name:     "tag with sha",
			image:    "myimage:sha-abc123",
			expected: "sha-abc123",
		},
		{
			name:     "image with digest",
			image:    "nginx@sha256:abc123",
			expected: "sha256:abc123",
		},
		{
			name:     "full image with digest",
			image:    "ghcr.io/stakater/reloader@sha256:deadbeef",
			expected: "sha256:deadbeef",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := GetImageTag(tt.image)
			if result != tt.expected {
				t.Errorf("GetImageTag(%q) = %q, want %q", tt.image, result, tt.expected)
			}
		})
	}
}

func TestReloaderDeploymentName(t *testing.T) {
	tests := []struct {
		name        string
		releaseName string
		expected    string
	}{
		{
			name:        "default release name",
			releaseName: "",
			expected:    "reloader-reloader",
		},
		{
			name:        "custom release name",
			releaseName: "my-reloader",
			expected:    "my-reloader-reloader",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ReloaderDeploymentName(tt.releaseName)
			if result != tt.expected {
				t.Errorf("ReloaderDeploymentName(%q) = %q, want %q", tt.releaseName, result, tt.expected)
			}
		})
	}
}

func TestReloaderPodSelector(t *testing.T) {
	tests := []struct {
		name        string
		releaseName string
		expected    string
	}{
		{
			name:        "default release name",
			releaseName: "",
			expected:    "app=reloader-reloader",
		},
		{
			name:        "custom release name",
			releaseName: "my-reloader",
			expected:    "app=my-reloader-reloader",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ReloaderPodSelector(tt.releaseName)
			if result != tt.expected {
				t.Errorf("ReloaderPodSelector(%q) = %q, want %q", tt.releaseName, result, tt.expected)
			}
		})
	}
}

func TestHelmSetArgs(t *testing.T) {
	tests := []struct {
		name    string
		values  map[string]string
		mutant  string
		want    []string
		wantErr bool
	}{
		{
			name:   "no mutant: values in a stable order",
			values: map[string]string{"b": "2", "a": "1"},
			want:   []string{"--set", "a=1", "--set", "b=2"},
		},
		{
			name:   "noop mutant: never-matching selectors come last and override the suite's",
			values: map[string]string{"reloader.namespaceSelector": "env=test", "a": "1"},
			mutant: MutantNoop,
			want: []string{
				"--set", "a=1",
				"--set", "reloader.namespaceSelector=env=test",
				// The chart renders the namespace selector only in global mode, so the mutant
				// forces global mode, whatever the suite's scope (the CSI suite is scoped).
				"--set", "reloader.watchGlobally=true",
				"--set", "reloader.namespaces=null",
				"--set", "reloader.namespaceSelector=" + mutantNeverLabel,
				"--set", "reloader.resourceLabelSelector=" + mutantNeverLabel,
			},
		},
		{
			name:    "unknown mutant is an error, not an unmutated run",
			mutant:  "nope",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := helmSetArgs(tt.values, tt.mutant)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if strings.Join(got, " ") != strings.Join(tt.want, " ") {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}
