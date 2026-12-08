package fold

import "testing"

func TestString(t *testing.T) {
	cases := map[string]string{
		"Muzică":                 "muzica",
		"ĂÂÎȘȚ ăâîșț":            "aaist aaist",
		"Şi ţara (cedilla)":      "si tara (cedilla)",
		"București":              "bucuresti",
		"plain ASCII stays":      "plain ascii stays",
		"Café Élysée keeps é/É.": "café élysée keeps é/é.",
	}
	for in, want := range cases {
		if got := String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContains(t *testing.T) {
	if !Contains("Concert de MUZICĂ clasică", "muzica") {
		t.Error("plain query should find accented text")
	}
	if !Contains("Teatrul Mic", "teatrul mîc") {
		t.Error("accented query should find plain text")
	}
	if Contains("jazz", "rock") {
		t.Error("unrelated words matched")
	}
}
