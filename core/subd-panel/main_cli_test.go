package main

import (
	"fmt"
	"testing"
)

func TestParseCLIArgs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantCfg     string
		wantVersion bool
		wantErr     bool
	}{
		{
			name:    "default when no args",
			args:    nil,
			wantCfg: "/etc/subd/config.json",
		},
		{
			name:    "single positional path",
			args:    []string{"/tmp/custom.json"},
			wantCfg: "/tmp/custom.json",
		},
		{
			name:    "single dash config flag",
			args:    []string{"-config", "/etc/subd/config.json"},
			wantCfg: "/etc/subd/config.json",
		},
		{
			name:    "double dash config flag",
			args:    []string{"--config", "/tmp/double.json"},
			wantCfg: "/tmp/double.json",
		},
		{
			name:    "single dash config equals",
			args:    []string{"-config=/tmp/eq1.json"},
			wantCfg: "/tmp/eq1.json",
		},
		{
			name:    "double dash config equals",
			args:    []string{"--config=/tmp/eq2.json"},
			wantCfg: "/tmp/eq2.json",
		},
		{
			name:        "double dash version",
			args:        []string{"--version"},
			wantCfg:     "/etc/subd/config.json",
			wantVersion: true,
		},
		{
			name:        "single dash version",
			args:        []string{"-version"},
			wantCfg:     "/etc/subd/config.json",
			wantVersion: true,
		},
		{
			name:        "short -V version",
			args:        []string{"-V"},
			wantCfg:     "/etc/subd/config.json",
			wantVersion: true,
		},
		{
			name:    "unknown flag rejected",
			args:    []string{"--unknown"},
			wantErr: true,
		},
		{
			name:    "unknown short flag rejected",
			args:    []string{"-x"},
			wantErr: true,
		},
		{
			name:    "missing -config value",
			args:    []string{"-config"},
			wantErr: true,
		},
		{
			name:    "missing --config value",
			args:    []string{"--config"},
			wantErr: true,
		},
		{
			name:    "empty -config= value",
			args:    []string{"-config="},
			wantErr: true,
		},
		{
			name:    "empty --config= value",
			args:    []string{"--config="},
			wantErr: true,
		},
		{
			name:    "extra positional argument rejected",
			args:    []string{"/tmp/one.json", "/tmp/two.json"},
			wantErr: true,
		},
		{
			name:    "positional plus config flag rejected",
			args:    []string{"-config", "/tmp/one.json", "/tmp/two.json"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotCfg, gotVer, err := parseCLIArgs(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for args %v, got cfg=%q version=%v", tc.args, gotCfg, gotVer)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for args %v: %v", tc.args, err)
			}
			if gotCfg != tc.wantCfg {
				t.Fatalf("cfgPath = %q, want %q", gotCfg, tc.wantCfg)
			}
			if gotVer != tc.wantVersion {
				t.Fatalf("showVersion = %v, want %v", gotVer, tc.wantVersion)
			}
		})
	}
}

func TestBuildVersionDefaults(t *testing.T) {
	got := fmt.Sprintf("subd %s (%s)", buildCommit, buildTime)
	if got != "subd dev (unknown)" {
		t.Fatalf("default version string = %q, want %q", got, "subd dev (unknown)")
	}
}
