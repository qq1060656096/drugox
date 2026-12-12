package mmigrate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSQL(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
		noTx bool
	}{
		{name: "empty", src: ""},
		{name: "only comments", src: "-- nothing;\n\n  -- here;\n"},
		{
			name: "two statements",
			src:  "CREATE TABLE a (id INT);\nCREATE INDEX i ON a (id);\n",
			want: []string{"CREATE TABLE a (id INT)", "CREATE INDEX i ON a (id)"},
		},
		{name: "last without semicolon", src: "SELECT 1;\nSELECT 2\n", want: []string{"SELECT 1", "SELECT 2"}},
		{
			name: "statement across lines",
			src:  "CREATE TABLE a (\n  id INT,\n  name VARCHAR(8)\n);\n",
			want: []string{"CREATE TABLE a (\n  id INT,\n  name VARCHAR(8)\n)"},
		},
		{
			name: "trailing comment after semicolon",
			src:  "CREATE TABLE a (id INT); -- create a; really\nSELECT 1;\t-- done",
			want: []string{"CREATE TABLE a (id INT)", "SELECT 1"},
		},
		{
			name: "comment inside statement kept",
			src:  "CREATE TABLE a (\n  -- the id;\n  id INT -- not the end;\n);",
			want: []string{"CREATE TABLE a (\n  -- the id;\n  id INT -- not the end;\n)"},
		},
		{name: "dashes inside a word are not a comment", src: "SELECT '--x';", want: []string{"SELECT '--x'"}},
		{name: "semicolon inside a line does not split", src: "INSERT INTO a VALUES ('x;y');", want: []string{"INSERT INTO a VALUES ('x;y')"}},
		{name: "semicolon at line end splits", src: "SELECT 'a;\nb';", want: []string{"SELECT 'a", "b'"}},
		{
			name: "statement block",
			src: "CREATE TABLE a (id INT);\n\n-- +mmigrate StatementBegin\nCREATE TRIGGER t BEFORE INSERT ON a FOR EACH ROW\nBEGIN\n  SET NEW.id = 1;\nEND;\n" +
				"-- +mmigrate StatementEnd\nSELECT 1;\n",
			want: []string{
				"CREATE TABLE a (id INT)",
				"CREATE TRIGGER t BEFORE INSERT ON a FOR EACH ROW\nBEGIN\n  SET NEW.id = 1;\nEND;",
				"SELECT 1",
			},
		},
		{
			name: "block keeps comments as is",
			src:  "--   +mmigrate   StatementBegin\nBEGIN\n  -- it's fine;\n  NULL;\nEND;\n-- +mmigrate StatementEnd",
			want: []string{"BEGIN\n  -- it's fine;\n  NULL;\nEND;"},
		},
		{name: "empty block", src: "-- +mmigrate StatementBegin\n-- +mmigrate StatementEnd\nSELECT 1;", want: []string{"SELECT 1"}},
		{
			name: "no transaction",
			src:  "-- +mmigrate NoTransaction\nCREATE INDEX CONCURRENTLY i ON a (id);\n",
			want: []string{"CREATE INDEX CONCURRENTLY i ON a (id)"},
			noTx: true,
		},
		{name: "other comments are not directives", src: "-- mmigrate StatementBegin\n--+ StatementBegin\nSELECT 1;", want: []string{"SELECT 1"}},
		{name: "windows line endings", src: "SELECT 1;\r\nSELECT 2;\r\n", want: []string{"SELECT 1", "SELECT 2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseSQL(tt.src)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.statements)
			assert.Equal(t, tt.noTx, got.noTransaction)
		})
	}
}

func TestParseSQLErrors(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{name: "begin without end", src: "SELECT 1;\n-- +mmigrate StatementBegin\nSELECT 2;", wantErr: "line 2: +mmigrate StatementBegin without StatementEnd"},
		{name: "end without begin", src: "SELECT 1;\n-- +mmigrate StatementEnd", wantErr: "line 2: +mmigrate StatementEnd without StatementBegin"},
		{
			name:    "nested begin",
			src:     "-- +mmigrate StatementBegin\n-- +mmigrate StatementBegin\n-- +mmigrate StatementEnd",
			wantErr: "line 2: +mmigrate StatementBegin inside the block started at line 1",
		},
		{
			name:    "no transaction inside block",
			src:     "-- +mmigrate StatementBegin\n-- +mmigrate NoTransaction\n-- +mmigrate StatementEnd",
			wantErr: "line 2: +mmigrate NoTransaction inside the block started at line 1",
		},
		{
			name:    "begin inside a statement",
			src:     "SELECT 1\n-- +mmigrate StatementBegin\nSELECT 2;\n-- +mmigrate StatementEnd",
			wantErr: "line 2: +mmigrate StatementBegin inside a statement, end the statement with a semicolon first",
		},
		{name: "unknown directive", src: "-- +mmigrate statementbegin\n", wantErr: `line 1: unknown directive "+mmigrate statementbegin"`},
		{name: "directive without name", src: "-- +mmigrate\n", wantErr: `line 1: unknown directive "+mmigrate "`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseSQL(tt.src)
			require.EqualError(t, err, tt.wantErr)
		})
	}
}
