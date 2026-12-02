package models

import (
	"bytes"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestJSONBPostgresEncoding(t *testing.T) {
	for _, value := range []JSONB{
		JSONB(`["WiFi","AC"]`),
		JSONB(`[]`),
		JSONB(`["Driver's seat"]`),
	} {
		for _, tc := range []struct {
			name   string
			oid    uint32
			format int16
			want   []byte
		}{
			{"simple protocol", 0, pgtype.TextFormatCode, []byte(value)},
			{"jsonb text", pgtype.JSONBOID, pgtype.TextFormatCode, []byte(value)},
			{"jsonb binary", pgtype.JSONBOID, pgtype.BinaryFormatCode, append([]byte{1}, value...)},
		} {
			t.Run(string(value)+"/"+tc.name, func(t *testing.T) {
				got, err := pgtype.NewMap().Encode(tc.oid, tc.format, value, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, tc.want) {
					t.Fatalf("encoded JSONB = %q, want %q", got, tc.want)
				}
			})
		}
	}
}
