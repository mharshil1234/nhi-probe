package detect

import (
	"strings"
	"testing"

	"github.com/mharshil1234/nhi-probe/internal/testsecret"
)

func TestMatchProviders(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		ctx      Context
		provider string
	}{
		{name: "GitHub PAT", line: testsecret.GitHub("123456789012345678901234567890123456"), provider: "github_pat"},
		{name: "Slack", line: testsecret.Slack("1234567890-abcdefghij"), provider: "slack"},
		{name: "Notion", line: testsecret.Notion("1234567890123456789012345678901234567890123456"), provider: "notion"},
		{name: "Notion legacy", line: testsecret.NotionLegacy("12345678901234567890123456789012"), provider: "notion"},
		{name: "OpenAI", line: testsecret.OpenAI("abcdefghij1234567890ABCDEFGHIJ1234567890abcdefghij12"), provider: "openai"},
		{name: "Anthropic", line: testsecret.Anthropic("12345678901234567890"), provider: "anthropic"},
		{name: "AWS access key", line: testsecret.AWS("1234567890ABCDEF"), provider: "aws_access_key"},
		{name: "Google service account JSON", line: `{"type":"service_account","private_key_id":"fake-key-id-1234567890","private_key":"fake-private-key-material"}`, provider: "google_service_account_key"},
		{name: "Azure OpenAI env", line: "AZURE_OPENAI_API_KEY=fake-azure-openai-key-value", ctx: Context{EnvVar: "AZURE_OPENAI_API_KEY"}, provider: "azure_openai"},
		{name: "Azure OpenAI host", line: "fake-azure-openai-key-value", ctx: Context{Host: "example.openai.azure.com"}, provider: "azure_openai"},
		{name: "Azure Foundry env", line: "fake-foundry-key-value", ctx: Context{EnvVar: "AZURE_AI_FOUNDRY_KEY"}, provider: "azure_openai"},
		{name: "Entra client secret", line: "ENTRA_CLIENT_SECRET=fake-entra-secret-value", ctx: Context{EnvVar: "ENTRA_CLIENT_SECRET"}, provider: "entra_client_secret"},
		{name: "Azure storage account key", line: "AZURE_STORAGE_ACCOUNT_KEY=abcdefghijklmnopqrstuvwxyz0123456789+/==", ctx: Context{EnvVar: "AZURE_STORAGE_ACCOUNT_KEY"}, provider: "azure_storage_account_key"},
		{name: "Google API key", line: testsecret.Google("12345678901234567890123456789012345"), provider: "google_api_key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := Match(tt.line, tt.ctx)
			var found *Finding
			for i := range findings {
				if findings[i].Provider == tt.provider {
					found = &findings[i]
					break
				}
			}
			if found == nil {
				t.Fatal("Match() did not find the expected provider")
			}
			if found.Fingerprint == "" || len(found.Fingerprint) != 12 {
				t.Errorf("finding fingerprint = %q, want 12 hex characters", found.Fingerprint)
			}
			if found.Masked == "" {
				t.Error("finding mask is empty")
			}
			if strings.Contains(found.Masked, tt.line) || found.Fingerprint == tt.line {
				t.Error("finding exposed the full input")
			}
		})
	}
}

func TestRegisteredDetectorsHaveNames(t *testing.T) {
	for _, detector := range defaultRegistry.detectors {
		if detector.Name() == "" {
			t.Error("registered detector has an empty name")
		}
	}
}

func TestMatchRequiresAzureContext(t *testing.T) {
	if findings := Match("fake-azure-openai-key-value", Context{}); len(findings) != 0 {
		t.Errorf("Match() = %+v, want no match without Azure context", findings)
	}
}

func FuzzMatchDoesNotExposeInput(f *testing.F) {
	f.Add(testsecret.OpenAI("abcdefghij1234567890ABCDEFGHIJ1234567890abcdefghij12"), "")
	f.Add("fake-azure-openai-key-value", "AZURE_OPENAI_API_KEY")
	f.Add("abcdefghijklmnopqrstuvwxyz0123456789+/==", "AZURE_STORAGE_ACCOUNT_KEY")

	f.Fuzz(func(t *testing.T, line, envVar string) {
		findings := Match(line, Context{EnvVar: envVar})
		for _, finding := range findings {
			if line != "" && finding.Masked == line {
				t.Fatal("finding mask exposed the complete input")
			}
			if finding.Fingerprint == line {
				t.Fatal("finding fingerprint exposed the complete input")
			}
		}
	})
}

func TestMatchRejectsWordInteriorMatches(t *testing.T) {
	lines := []string{
		"yankoleNyoroNzimaOsageOttomaansk-TurksPangasinanPahlaviPam",
		"sSamaritaansk" + "-ArameeskSamburuSasakSantaliNgambaySanguSiciliaanskScho",
		"iskacoliadangmeadygeisktunisisk" + "-arabiskafrihiliaghemainuakkadiskalabamaa",
		"rumauritisk-kreolskmellomirskmakhuwa-meettometa",
		"my_sec" + "ret_12345678901234567890123456789012",
		"XAK" + "IA1234567890ABCDEF",
		"AK" + "IA1234567890ABCDEFGHIJ",
	}
	for _, line := range lines {
		if findings := Match(line, Context{}); len(findings) != 0 {
			t.Errorf("Match(%q) = %d findings, want 0 (%s)", line, len(findings), findings[0].Provider)
		}
	}
}
