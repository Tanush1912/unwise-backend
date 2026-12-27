package database

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPasswordWithAt(t *testing.T) {
	for address, password := range map[string]string{
		"postgresql://me:a@b@@db.example.com:5432/postgres":                "a@b@",
		"postgresql://me:a%40b@db.example.com:5432/postgres":               "a@b",
		"postgres://me:plain@db.example.com:5432/postgres?sslmode=disable": "plain",
	} {
		config, err := pgx.ParseConfig(escapeLogin(address))
		if err != nil || config.Host != "db.example.com" || config.Password != password {
			t.Errorf("%s: %v", address, err)
		}
	}
}
