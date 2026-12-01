package connections

import (
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/auth"
)

// The catalog offers a service by its environment variables and the page that
// makes its key, and an MCP server by its remote URL alone, each by the
// connection id the snapshots use.
func TestCatalogEntriesAreAsTheSnapshotsNameThem(t *testing.T) {
	// Arrange
	seen := map[string]bool{}
	services, servers := 0, 0

	// Act
	for _, entry := range Catalog() {
		// Assert
		if seen[entry.ID] || !strings.HasPrefix(entry.ID, entry.Kind+":") || entry.ID != strings.ToLower(entry.ID) || !strings.HasPrefix(entry.URL, "https://") || entry.Credentials == nil {
			t.Fatalf("entry = %+v, want a new id of its kind in lower case, an https URL and a list of credentials", entry)
		}
		seen[entry.ID] = true
		switch entry.Kind {
		case "service":
			services++
			if len(entry.Credentials) == 0 || slices.ContainsFunc(entry.Credentials, func(name string) bool { return !auth.ValidEnvName(name) || auth.IsHarnessBillingKey(name) }) {
				t.Fatalf("service = %+v, want its environment variable names, none a harness billing key no goblin is given", entry)
			}
		case "mcp":
			servers++
			if len(entry.Credentials) != 0 {
				t.Fatalf("MCP server = %+v, want no credentials", entry)
			}
		default:
			t.Fatalf("entry = %+v, want service or mcp", entry)
		}
	}
	if services != 9 || servers != 11 {
		t.Fatalf("catalog has %d services and %d MCP servers, want 9 and 11", services, servers)
	}
}

func TestCatalogEntryByIDFindsOnlyWhatTheCatalogOffers(t *testing.T) {
	cases := []struct {
		id, name, url string
		isOffered     bool
	}{
		{id: "service:stripe", name: "Stripe", url: "https://dashboard.stripe.com/apikeys", isOffered: true},
		{id: "mcp:stripe", name: "Stripe", url: "https://mcp.stripe.com", isOffered: true},
		{id: "mcp:huggingface", name: "Hugging Face", url: "https://huggingface.co/mcp", isOffered: true},
		{id: "service:linear"},
		{id: "service:openai"},
		{id: "service:anthropic"},
		{id: "service:gemini"},
		{id: "mcp:"},
		{id: "stripe"},
		{id: ""},
	}
	for _, test := range cases {
		t.Run(test.id, func(t *testing.T) {
			// Act
			entry, isOffered := CatalogEntryByID(test.id)

			// Assert
			if isOffered != test.isOffered || entry.Name != test.name || entry.URL != test.url {
				t.Fatalf("CatalogEntryByID(%q) = %+v %v, want %q at %q offered %v", test.id, entry, isOffered, test.name, test.url, test.isOffered)
			}
		})
	}
}

func TestCatalogCannotBeChangedThroughWhatItReturns(t *testing.T) {
	// Arrange
	Catalog()[0].Credentials[0] = "CHANGED"
	entry, _ := CatalogEntryByID("service:stripe")
	entry.Credentials[0] = "CHANGED"

	// Act
	again, _ := CatalogEntryByID("service:stripe")

	// Assert
	if again.Credentials[0] != "STRIPE_SECRET_KEY" || Catalog()[0].Credentials[0] != "STRIPE_SECRET_KEY" {
		t.Fatalf("catalog = %+v, want it as written", again)
	}
}
