package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistrationRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", RegistrationFileName)
	want := Registration{URL: "http://127.0.0.1:51234", PID: 4321, EnableStudio: true}
	if err := WriteRegistration(path, want); err != nil {
		t.Fatalf("WriteRegistration: %v", err)
	}
	got, err := ReadRegistration(path)
	if err != nil {
		t.Fatalf("ReadRegistration: %v", err)
	}
	if got != want {
		t.Fatalf("registration = %+v, want %+v", got, want)
	}
	if _, statErr := os.Stat(path + ".tmp"); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("temp file must not remain after publish, stat err = %v", statErr)
	}
}

func TestReadRegistrationMissingAndInvalid(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadRegistration(filepath.Join(dir, "absent.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file err = %v, want os.ErrNotExist", err)
	}
	for name, body := range map[string]string{
		"garbage.json":     "not json",
		"nourl.json":       `{"pid":7}`,
		"nopid.json":       `{"url":"http://127.0.0.1:1"}`,
		"negativepid.json": `{"url":"http://127.0.0.1:1","pid":-3}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadRegistration(path); err == nil {
			t.Fatalf("%s must be rejected", name)
		}
	}
}

func TestRemoveRegistrationOnlyRemovesOwnPID(t *testing.T) {
	path := filepath.Join(t.TempDir(), RegistrationFileName)
	if err := WriteRegistration(path, Registration{URL: "http://127.0.0.1:2", PID: 200}); err != nil {
		t.Fatal(err)
	}
	RemoveRegistration(path, 100)
	if _, err := ReadRegistration(path); err != nil {
		t.Fatalf("registration of a newer server must survive a foreign remove: %v", err)
	}
	RemoveRegistration(path, 200)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("own registration must be removed, stat err = %v", err)
	}
}
