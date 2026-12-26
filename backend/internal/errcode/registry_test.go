package errcode

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestAllBuiltinCodesValidUniqueAndSorted(t *testing.T) {
	defs := All()
	const minRegisteredCodes = 110
	if len(defs) < minRegisteredCodes {
		t.Fatalf("All() returned %d definitions, want >= %d", len(defs), minRegisteredCodes)
	}
	wantTotal := len(builtinDefinitions) + len(assetDefinitions)
	if len(defs) != wantTotal {
		t.Fatalf("All() returned %d definitions, want %d (builtin=%d + asset=%d)", len(defs), wantTotal, len(builtinDefinitions), len(assetDefinitions))
	}

	seen := make(map[Code]struct{}, len(defs))
	for i, d := range defs {
		code := strings.TrimSpace(string(d.Code))
		if code == "" {
			t.Fatalf("index %d: empty code in module %q", i, d.Module)
		}
		if code != string(d.Code) {
			t.Fatalf("index %d: code %q contains leading or trailing whitespace", i, d.Code)
		}
		if _, dup := seen[d.Code]; dup {
			t.Fatalf("duplicate builtin code %q", d.Code)
		}
		seen[d.Code] = struct{}{}
		if d.HTTPStatus < 400 || d.HTTPStatus > 599 {
			t.Fatalf("code %q: invalid HTTP status %d", d.Code, d.HTTPStatus)
		}
		if strings.TrimSpace(d.Module) == "" {
			t.Fatalf("code %q: missing module", d.Code)
		}
		if strings.TrimSpace(d.DefaultMessage) == "" {
			t.Fatalf("code %q: missing default message", d.Code)
		}
		if i > 0 && string(defs[i-1].Code) >= string(d.Code) {
			t.Fatalf("All() is not strictly sorted at %q -> %q", defs[i-1].Code, d.Code)
		}
	}
}

func TestBuildRegistryValidation(t *testing.T) {
	tests := []struct {
		name    string
		defs    []Definition
		wantErr string
	}{
		{
			name: "empty code",
			defs: []Definition{
				{Code: "", HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "bad"},
			},
			wantErr: "empty code",
		},
		{
			name: "whitespace code",
			defs: []Definition{
				{Code: "   ", HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "bad"},
			},
			wantErr: "empty code",
		},
		{
			name: "duplicate code",
			defs: []Definition{
				{Code: "SAMPLE_ERR", HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "first"},
				{Code: " SAMPLE_ERR ", HTTPStatus: http.StatusConflict, Module: "common", DefaultMessage: "second"},
			},
			wantErr: "duplicate code",
		},
		{
			name: "status below 400",
			defs: []Definition{
				{Code: "OK_STATUS", HTTPStatus: http.StatusOK, Module: "common", DefaultMessage: "bad"},
			},
			wantErr: "invalid HTTP status",
		},
		{
			name: "status 399",
			defs: []Definition{
				{Code: "LOW_STATUS", HTTPStatus: 399, Module: "common", DefaultMessage: "bad"},
			},
			wantErr: "invalid HTTP status",
		},
		{
			name: "status 600",
			defs: []Definition{
				{Code: "HIGH_STATUS", HTTPStatus: 600, Module: "common", DefaultMessage: "bad"},
			},
			wantErr: "invalid HTTP status",
		},
		{
			name: "missing module",
			defs: []Definition{
				{Code: "NO_MODULE", HTTPStatus: http.StatusBadRequest, Module: "  ", DefaultMessage: "bad"},
			},
			wantErr: "missing module",
		},
		{
			name: "missing default message",
			defs: []Definition{
				{Code: "NO_MSG", HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: ""},
			},
			wantErr: "missing default message",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildRegistry(tc.defs); err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			} else if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}

	reg, err := BuildRegistry([]Definition{
		{Code: " CUSTOM_ERR ", HTTPStatus: http.StatusTeapot, Module: "custom", DefaultMessage: "custom failure"},
	})
	if err != nil {
		t.Fatalf("unexpected error building valid registry: %v", err)
	}
	got, ok := reg["CUSTOM_ERR"]
	if !ok || got.Code != "CUSTOM_ERR" || got.HTTPStatus != http.StatusTeapot {
		t.Fatalf("unexpected trimmed entry: ok=%v def=%+v", ok, got)
	}
}

func TestLookupAndMustLookup(t *testing.T) {
	def, ok := Lookup(FeatureResourceBusy)
	if !ok {
		t.Fatalf("expected %q to be registered", FeatureResourceBusy)
	}
	if def.Code != FeatureResourceBusy || def.HTTPStatus != http.StatusConflict || def.DefaultMessage == "" {
		t.Fatalf("unexpected definition: %+v", def)
	}

	mustDef := MustLookup(InternalError)
	if mustDef.Code != InternalError || mustDef.HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("unexpected MustLookup definition: %+v", mustDef)
	}

	if missing, exists := Lookup("DEFINITELY_UNKNOWN_CODE"); exists || missing != (Definition{}) {
		t.Fatalf("expected missing lookup to return zero value and false, got ok=%v def=%+v", exists, missing)
	}

	defer func() {
		rec := recover()
		if rec == nil {
			t.Fatal("expected MustLookup to panic for unknown code")
		}
		if !strings.Contains(rec.(string), "DEFINITELY_UNKNOWN_CODE") {
			t.Fatalf("unexpected panic message: %v", rec)
		}
	}()
	_ = MustLookup("DEFINITELY_UNKNOWN_CODE")
}

func TestRepresentativeDomainCodesLookupAndStatus(t *testing.T) {
	cases := []struct {
		code       Code
		wantStatus int
		wantModule string
	}{
		// Sensory & voice
		{code: TTSInterrupted, wantStatus: 499, wantModule: "sensory"},
		{code: VoiceFeatureDisabled, wantStatus: http.StatusConflict, wantModule: "sensory"},
		{code: SensoryUnavailable, wantStatus: http.StatusServiceUnavailable, wantModule: "sensory"},
		// Models & runtime management
		{code: ModelNotFound, wantStatus: http.StatusNotFound, wantModule: "modelmgr"},
		{code: TooManyDownloads, wantStatus: http.StatusTooManyRequests, wantModule: "modelmgr"},
		{code: DownloadsInFlight, wantStatus: http.StatusConflict, wantModule: "modelmgr"},
		// Live2D assets
		{code: Live2DFileNotFound, wantStatus: http.StatusNotFound, wantModule: "live2d"},
		{code: BuiltinLive2DReadOnly, wantStatus: http.StatusForbidden, wantModule: "live2d"},
		{code: Live2DTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantModule: "live2d"},
		{code: Live2DTimeout, wantStatus: http.StatusGatewayTimeout, wantModule: "live2d"},
		// Character & voice packs
		{code: UnsafeArchive, wantStatus: http.StatusBadRequest, wantModule: "pack"},
		{code: PackTimeout, wantStatus: http.StatusGatewayTimeout, wantModule: "pack"},
		{code: VoicePackSynthBusy, wantStatus: http.StatusConflict, wantModule: "voicepack"},
		{code: VoiceAudioNotFound, wantStatus: http.StatusNotFound, wantModule: "voicepack"},
		// Pet assets
		{code: BuiltinPetAssetReadOnly, wantStatus: http.StatusForbidden, wantModule: "petassets"},
		{code: PetAssetTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantModule: "petassets"},
		{code: PetAssetNotFound, wantStatus: http.StatusNotFound, wantModule: "petassets"},
		// Minigames
		{code: MinigameArchiveTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantModule: "minigame"},
		{code: BuiltinMinigameReadOnly, wantStatus: http.StatusForbidden, wantModule: "minigame"},
		{code: InvalidMinigameManifest, wantStatus: http.StatusBadRequest, wantModule: "minigame"},
		{code: MinigameFileNotFound, wantStatus: http.StatusNotFound, wantModule: "minigame"},
		// Bundles
		{code: BundleTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantModule: "bundle"},
		{code: PersonaNotFound, wantStatus: http.StatusNotFound, wantModule: "bundle"},
		{code: InvalidBundle, wantStatus: http.StatusBadRequest, wantModule: "bundle"},
		// DSH & chat
		{code: DSHNotReady, wantStatus: http.StatusServiceUnavailable, wantModule: "dsh"},
		{code: ChatSendFailed, wantStatus: http.StatusBadGateway, wantModule: "chat"},
	}

	for _, tc := range cases {
		t.Run(string(tc.code), func(t *testing.T) {
			def, ok := Lookup(tc.code)
			if !ok {
				t.Fatalf("expected code %q to be registered", tc.code)
			}
			if def.Code != tc.code {
				t.Fatalf("code = %q, want %q", def.Code, tc.code)
			}
			if def.HTTPStatus != tc.wantStatus {
				t.Fatalf("HTTPStatus for %q = %d, want %d", tc.code, def.HTTPStatus, tc.wantStatus)
			}
			if def.Module != tc.wantModule {
				t.Fatalf("Module for %q = %q, want %q", tc.code, def.Module, tc.wantModule)
			}
			if strings.TrimSpace(def.DefaultMessage) == "" {
				t.Fatalf("DefaultMessage for %q is empty", tc.code)
			}
		})
	}
}

func TestAllDeclaredCodeConstantsAreRegistered(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read errcode dir failed: %v", err)
	}
	fset := token.NewFileSet()
	declared := make(map[Code]string)
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s failed: %v", name, parseErr)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				typIdent, ok := vs.Type.(*ast.Ident)
				if !ok || typIdent.Name != "Code" {
					continue
				}
				for i, ident := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					val, unqErr := strconv.Unquote(lit.Value)
					if unqErr != nil {
						t.Fatalf("unquote %s.%s failed: %v", name, ident.Name, unqErr)
					}
					declared[Code(val)] = ident.Name
				}
			}
		}
	}
	if len(declared) == 0 {
		t.Fatalf("no Code constants discovered")
	}
	for code, constName := range declared {
		if _, ok := Lookup(code); !ok {
			t.Errorf("declared Code constant %s (%q) is missing from errcode registry", constName, code)
		}
	}
	if len(declared) != len(All()) {
		t.Fatalf("declared Code constants = %d, registered definitions = %d", len(declared), len(All()))
	}
}
