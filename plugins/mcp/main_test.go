package main

import (
	"path/filepath"
	"testing"
)

func TestResolveWorkflowStoreDirectory(t *testing.T) {
	tests := []struct {
		name, explicit, configDirectory, tempDirectory, want string
		wantErr                                              bool
	}{
		{
			name:            "explicit override",
			explicit:        "/data/stepharbor/workflows",
			configDirectory: "/home/test/.config",
			tempDirectory:   "/tmp",
			want:            "/data/stepharbor/workflows",
		},
		{
			name:            "user config default",
			configDirectory: "/home/test/.config",
			tempDirectory:   "/tmp",
			want:            filepath.Join("/home/test/.config", "stepharbor", "workflows"),
		},
		{
			name:          "sanitized process fallback",
			tempDirectory: "/tmp",
			want:          filepath.Join("/tmp", "stepharbor", "workflows"),
		},
		{
			name:    "no writable base directory",
			wantErr: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := resolveWorkflowStoreDirectory(test.explicit, test.configDirectory, test.tempDirectory)
			if test.wantErr {
				if err == nil {
					t.Fatal("expected directory resolution error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("directory=%q want=%q", got, test.want)
			}
		})
	}
}
