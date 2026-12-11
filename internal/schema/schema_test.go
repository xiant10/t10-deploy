package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"

	t10deploy "t10-deploy"
	"t10-deploy/internal/app"
	"t10-deploy/internal/catalog"
	"t10-deploy/internal/release"
	"t10-deploy/internal/schema"
)

func configSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	cat, err := catalog.Load(t10deploy.Modules())
	if err != nil {
		t.Fatal(err)
	}
	b, err := schema.JSON(schema.Config(cat))
	if err != nil {
		t.Fatal(err)
	}
	return compile(t, b)
}

func compile(t *testing.T, doc []byte) *jsonschema.Schema {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(string(doc)))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", v); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The committed files are what the code makes.
func TestCommittedSchemasAreCurrent(t *testing.T) {
	cat, err := catalog.Load(t10deploy.Modules())
	if err != nil {
		t.Fatal(err)
	}
	for file, v := range map[string]map[string]any{"t10.schema.json": schema.Config(cat), "module.schema.json": schema.Module()} {
		want, _ := schema.JSON(v)
		got, err := os.ReadFile(filepath.Join("..", "..", "schema", file))
		if err != nil || string(got) != string(want) {
			t.Errorf("schema/%s is out of date: run make schema", file)
		}
	}
}

// every config the tool accepts validates against the schema, and every one it
// rejects for a key or value error does not.
func TestSchemaAndToolAgree(t *testing.T) {
	s := configSchema(t)
	names := release.List(t10deploy.Releases())
	latest := names[len(names)-1]
	for _, kind := range []string{"valid", "invalid"} {
		files, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "configs", kind, "*.yaml"))
		if len(files) == 0 {
			t.Fatalf("no %s configs", kind)
		}
		for _, f := range files {
			t.Run(kind+"/"+filepath.Base(f), func(t *testing.T) {
				raw, _ := os.ReadFile(f)
				text := strings.ReplaceAll(string(raw), "release: LATEST", "release: "+latest)
				path := filepath.Join(t.TempDir(), "t10.yaml")
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				toolOK := false
				if p, err := app.Load(app.Options{Config: path}); err == nil && p.OK() {
					toolOK = true
				}
				var doc any
				if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
					t.Fatal(err)
				}
				schemaErr := s.Validate(normalize(doc))
				if kind == "valid" && (!toolOK || schemaErr != nil) {
					t.Errorf("tool accepts: %v, schema error: %v", toolOK, schemaErr)
				}
				if kind == "invalid" && (toolOK || schemaErr == nil) {
					t.Errorf("tool accepts: %v, schema accepts: %v", toolOK, schemaErr == nil)
				}
			})
		}
	}
}

// normalize turns yaml.v3's map[string]any (and any ints) into what the validator takes.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normalize(e)
		}
	case []any:
		for i, e := range x {
			x[i] = normalize(e)
		}
	case int:
		return float64(x)
	}
	return v
}

// Every shipped module file validates against the module schema.
func TestModuleSchemaAcceptsTheCatalog(t *testing.T) {
	b, _ := schema.JSON(schema.Module())
	s := compile(t, b)
	files, _ := filepath.Glob(filepath.Join("..", "..", "modules", "*.yaml"))
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		var doc any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(normalize(doc)); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
	}
}
