package main

import "testing"

func TestConfigureLogging_LogLevel(t *testing.T) {
	tests := []struct {
		level   string
		wantErr bool
	}{
		{level: ""},
		{level: "trace"},
		{level: "debug"},
		{level: "info"},
		{level: "warn"},
		{level: "warning"},
		{level: "error"},
		{level: "fatal"},
		{level: "panic"},
		{level: "INFO"},
		{level: "Debug"},
		{level: "verbose", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.level, func(t *testing.T) {
			_, err := configureLogging("", tt.level)
			if (err != nil) != tt.wantErr {
				t.Errorf("configureLogging(%q) error = %v, wantErr %v", tt.level, err, tt.wantErr)
			}
		})
	}
}
