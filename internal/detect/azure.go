package detect

import "strings"

type azureOpenAIDetector struct{}

func (azureOpenAIDetector) Name() string {
	return "azure_openai"
}

func (azureOpenAIDetector) Match(line string, ctx Context) []Finding {
	env, host := normalizedContext(ctx)
	if !containsAny(env, "AZURE_OPENAI", "AZURE_AI", "FOUNDRY") && !containsAny(host, "openai.azure.com", "services.ai.azure.com", "cognitiveservices.azure.com") {
		return nil
	}
	value := contextValue(line)
	if value == "" {
		return nil
	}
	return []Finding{finding("azure_openai", value, "https://management.azure.com/")}
}

type entraClientSecretDetector struct{}

func (entraClientSecretDetector) Name() string {
	return "entra_client_secret"
}

func (entraClientSecretDetector) Match(line string, ctx Context) []Finding {
	env, _ := normalizedContext(ctx)
	if !strings.Contains(env, "CLIENT_SECRET") || !containsAny(env, "AZURE", "ENTRA", "AAD", "MSAL") {
		return nil
	}
	value := contextValue(line)
	if value == "" {
		return nil
	}
	return []Finding{finding("entra_client_secret", value, "https://login.microsoftonline.com/")}
}

type azureStorageKeyDetector struct{}

func (azureStorageKeyDetector) Name() string {
	return "azure_storage_account_key"
}

func (azureStorageKeyDetector) Match(line string, ctx Context) []Finding {
	env, host := normalizedContext(ctx)
	nameMatch := strings.Contains(env, "STORAGE") && strings.Contains(env, "KEY")
	hostMatch := strings.Contains(host, ".blob.core.windows.net") || strings.Contains(host, ".file.core.windows.net") || strings.Contains(host, ".queue.core.windows.net") || strings.Contains(host, ".table.core.windows.net")
	if !nameMatch && !hostMatch {
		return nil
	}
	value := contextValue(line)
	if len(value) < 32 {
		return nil
	}
	for _, char := range value {
		if !(char >= 'A' && char <= 'Z') && !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && char != '+' && char != '/' && char != '=' {
			return nil
		}
	}
	return []Finding{finding("azure_storage_account_key", value, "https://management.azure.com/")}
}

func init() {
	Register(azureOpenAIDetector{})
	Register(entraClientSecretDetector{})
	Register(azureStorageKeyDetector{})
}
