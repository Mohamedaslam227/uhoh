package classify

import "testing"

func TestImage(t *testing.T) {
	tests := []struct {
		image string
		want  Kind
	}{
		{"postgres", "postgres"},
		{"postgres:16.6", "postgres"},
		{"ghcr.io/cloudnative-pg/postgresql:18.1-system-trixie", "postgres"},
		{"registry.example.com:5000/team/postgis:18-3.6-alpine", "postgres"},
		{"postgres@sha256:abc123", "postgres"},
		{"redis:8-alpine", "redis"},
		{"valkey/valkey:8", "redis"},
		{"registry.example.com/team/shop-central-postgis:18-3.6-alpine", "postgres"},
		{"team/shop-redis:7", "redis"},

		// Similar names that are not databases.
		{"postgres-exporter:0.15", App},
		{"redis-exporter:1.6", App},
		{"postgres-team/checkout:1.5", App},
		{"ghcr.io/cloudnative-pg/cloudnative-pg:1.30.0", App},
		{"ghcr.io/cloudnative-pg/pgbouncer:1.25.1", App},
		{"team/backup-postgres:1", App},
		{"registry.example.com/postgres-images/web:1", App},
		{"", App},
	}
	for _, tt := range tests {
		if got := Image(tt.image); got != tt.want {
			t.Errorf("Image(%q) = %q, want %q", tt.image, got, tt.want)
		}
	}
}

func TestContainer(t *testing.T) {
	tests := []struct {
		image, command string
		want           Kind
	}{
		{"cache:1", "redis-server --port 16379", "redis"},
		{"cache:1", "/bin/sh -c exec valkey-server /etc/valkey.conf", "redis"},
		{"cache:1", "redis-server /etc/s.conf --sentinel", App},
		{"db:1", "/bin/sh -c setup.sh && docker-entrypoint.sh postgres", "postgres"},
		{"db:1", "postgres -c max_connections=250", "postgres"},
		{"python:3.12", "/bin/sh -c pip install redis", App},
		{"web:1", "serve --db postgres", App},
	}
	for _, tt := range tests {
		if got := Container(tt.image, tt.command); got != tt.want {
			t.Errorf("Container(%q, %q) = %q, want %q", tt.image, tt.command, got, tt.want)
		}
	}
}
