package testsecret

const (
	githubPrefix       = "gh" + "p_"
	awsPrefix          = "AK" + "IA"
	slackPrefix        = "xox" + "b-"
	notionPrefix       = "ntn" + "_"
	notionLegacyPrefix = "sec" + "ret_"
	openAIPrefix       = "sk" + "-"
	anthropicPrefix    = "sk" + "-ant-"
	googlePrefix       = "AI" + "za"
)

func GitHub(body string) string {
	return githubPrefix + body
}

func AWS(body string) string {
	return awsPrefix + body
}

func Slack(body string) string {
	return slackPrefix + body
}

func Notion(body string) string {
	return notionPrefix + body
}

func NotionLegacy(body string) string {
	return notionLegacyPrefix + body
}

func OpenAI(body string) string {
	return openAIPrefix + body
}

func Anthropic(body string) string {
	return anthropicPrefix + body
}

func Google(body string) string {
	return googlePrefix + body
}
