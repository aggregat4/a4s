package jsonc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type settings struct {
	Name  string
	Port  int
	Hosts []string
}

func TestCommentsAndTrailingCommas(t *testing.T) {
	data := []byte(`// The settings.
{
	"name": "http://example.org/ /* kept */ \" // kept", // a comment
	/* "port": 1,
	   "hosts": [] */
	"port": 80,
	"hosts": [
		"a",
		"b", // the last one
	],
}
`)
	want := settings{Name: `http://example.org/ /* kept */ " // kept`, Port: 80, Hosts: []string{"a", "b"}}
	for _, unmarshal := range []func([]byte, any) error{Unmarshal, UnmarshalStrict} {
		var got settings
		require.NoError(t, unmarshal(data, &got))
		assert.Equal(t, want, got)
	}
}

func TestErrorsNameTheLine(t *testing.T) {
	for name, data := range map[string]string{
		"unquoted name":   "{\n// a comment\nport: 1\n}",
		"unquoted text":   "{\n\n\"name\": text\n}",
		"missing comma":   "{\n\"port\": 1\n\"name\": \"a\"\n}",
		"hash comment":    "{\n\n# comment\n}",
		"quoted number":   "{\n\n\"port\": \"1\"\n}",
		"text at the end": "{\n\n}}",
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, Unmarshal([]byte(data), new(settings)), "line 3: ")
			assert.ErrorContains(t, UnmarshalStrict([]byte(data), new(settings)), "line 3: ")
		})
	}
}

func TestOnlyStrictRefusesUnknownNames(t *testing.T) {
	data := []byte(`{"nmae": "a"}`)
	assert.NoError(t, Unmarshal(data, new(settings)))
	assert.ErrorContains(t, UnmarshalStrict(data, new(settings)), "nmae")
}
