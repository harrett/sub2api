package service

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"

	"github.com/tidwall/gjson"
)

func ExtractContentModerationText(protocol string, body []byte) string {
	return ExtractContentModerationInput(protocol, body).Text
}

func ExtractContentModerationInput(protocol string, body []byte) ContentModerationInput {
	return extractContentModerationInput(protocol, body, true)
}

// Keyword checks share semantic moderation's current-user boundaries, but must
// inspect client-supplied reminder blocks as ordinary user text.
func extractContentModerationKeywordText(protocol string, body []byte) string {
	_, keywords := extractContentModerationInputFast(protocol, body, true, false)
	return keywords
}

type moderationTextCollector struct {
	filterReminders bool
	keywordParts    *[]string
}

func extractContentModerationInput(protocol string, body []byte, filterReminders bool) ContentModerationInput {
	return extractContentModerationInputCore(protocol, body, filterReminders, true, nil)
}

// extractContentModerationInputFast 单次遍历请求体，同时产出语义审核输入（过滤 <system-reminder>）与本地关键词文本（保留 <system-reminder>）。
func extractContentModerationInputFast(protocol string, body []byte, includeKeywords, includeImages bool) (ContentModerationInput, string) {
	var kwParts []string
	var kwPtr *[]string
	if includeKeywords {
		kwPtr = &kwParts
	}
	content := extractContentModerationInputCore(protocol, body, true, includeImages, kwPtr)
	if protocol == ContentModerationProtocolOpenAIResponses {
		for index, part := range kwParts {
			kwParts[index] = codexHandoffKeywordText(part)
		}
	}
	return content, normalizeContentModerationText(strings.Join(kwParts, "\n"))
}

const codexHandoffPreface = "Another language model started to solve this problem and produced a summary of its thinking process. You also have access to the state of the tools that were used by that language model. Use this to build on the work that has already been done and avoid duplicating work. Here is the summary produced by the other language model, use the information in this summary to assist with your own analysis:"

func codexHandoffKeywordText(text string) string {
	summary, ok := strings.CutPrefix(text, codexHandoffPreface)
	if !ok {
		return text
	}
	summary = normalizeContentModerationText(summary)
	task, ok := strings.CutPrefix(summary, "## 当前任务 ")
	if !ok || !strings.HasPrefix(task, "用户最新实际工作需求： > ") {
		return text
	}
	current, history, ok := strings.Cut(task, " ## ")
	if !ok || strings.TrimSpace(strings.TrimPrefix(current, "用户最新实际工作需求： >")) == "" {
		return text
	}
	sections := []string{current}
	for _, section := range strings.Split(history, " ## ") {
		if !strings.HasPrefix(section, "工作约束 ") && !strings.HasPrefix(section, "前序已完成并应保留 ") && !strings.HasPrefix(section, "本轮已修改") {
			sections = append(sections, section)
		}
	}
	return strings.Join(sections, " ")
}

func extractContentModerationInputCore(protocol string, body []byte, filterReminders, includeImages bool, keywordParts *[]string) ContentModerationInput {
	collector := moderationTextCollector{filterReminders: filterReminders, keywordParts: keywordParts}
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return ContentModerationInput{}
	}
	var parts []string
	var images []string
	var imagesPtr *[]string
	if includeImages {
		imagesPtr = &images
	}
	switch protocol {
	case ContentModerationProtocolAnthropicMessages:
		collector.collectLastAnthropicUserMessage(gjson.GetBytes(body, "messages"), &parts, imagesPtr)
	case ContentModerationProtocolOpenAIChat:
		collector.collectLastRoleMessage(gjson.GetBytes(body, "messages"), "user", &parts, imagesPtr)
	case ContentModerationProtocolOpenAIResponses:
		collector.collectLastResponsesInput(gjson.GetBytes(body, "input"), &parts, imagesPtr)
	case ContentModerationProtocolGemini:
		collector.collectLastGeminiContent(gjson.GetBytes(body, "contents"), &parts, imagesPtr)
	case ContentModerationProtocolOpenAIImages:
		collector.addModerationText(&parts, gjson.GetBytes(body, "prompt").String())
		collector.collectContentValue(gjson.GetBytes(body, "images"), &parts, imagesPtr)
	case ContentModerationProtocolTypeSafeSystemOne:
		// System One carries no client-harness reminder blocks, so a literal
		// <system-reminder> is ordinary user text and must never be skipped.
		moderationTextCollector{keywordParts: keywordParts}.collectSystemOneInput(body, &parts)
	default:
		collector.collectLastResponsesInput(gjson.GetBytes(body, "input"), &parts, imagesPtr)
		collector.collectLastRoleMessage(gjson.GetBytes(body, "messages"), "user", &parts, imagesPtr)
		collector.collectLastGeminiContent(gjson.GetBytes(body, "contents"), &parts, imagesPtr)
	}
	out := ContentModerationInput{
		Text:   normalizeContentModerationText(strings.Join(parts, "\n")),
		Images: normalizeModerationImages(images),
	}
	if filterReminders {
		out.Normalize()
	}
	return out
}

// collectSystemOneInput moderates every client-controlled text of a System One
// request: question IDs, every question field except the validated type,
// unknown top-level extension fields, and the evaluated state. Object keys are
// sent to Jev as part of the JSON, so they are moderated like values.
func (collector moderationTextCollector) collectSystemOneInput(body []byte, parts *[]string) {
	root := gjson.ParseBytes(body)
	questions := root.Get("questions")
	if !questions.IsObject() {
		collector.collectSystemOneText(questions, parts)
	}
	questions.ForEach(func(id, question gjson.Result) bool {
		collector.addModerationText(parts, id.String())
		if !question.IsObject() {
			collector.collectSystemOneText(question, parts)
			return true
		}
		question.ForEach(func(field, value gjson.Result) bool {
			switch field.String() {
			case "type":
				return true
			case "instructions", "criteria":
			default:
				collector.addModerationText(parts, field.String())
			}
			collector.collectSystemOneText(value, parts)
			return true
		})
		return true
	})
	root.ForEach(func(field, value gjson.Result) bool {
		switch field.String() {
		case "model", "stream", "state", "questions":
			return true
		}
		collector.addModerationText(parts, field.String())
		collector.collectSystemOneText(value, parts)
		return true
	})
	collector.collectSystemOneText(root.Get("state"), parts)
}

func (collector moderationTextCollector) collectSystemOneText(value gjson.Result, parts *[]string) {
	switch {
	case !value.Exists():
		return
	case value.Type == gjson.String:
		collector.addModerationText(parts, value.String())
	case value.IsArray():
		value.ForEach(func(_, child gjson.Result) bool {
			collector.collectSystemOneText(child, parts)
			return true
		})
	case value.IsObject():
		value.ForEach(func(key, child gjson.Result) bool {
			collector.addModerationText(parts, key.String())
			collector.collectSystemOneText(child, parts)
			return true
		})
	}
}

func lastJSONArrayElement(arr gjson.Result) (gjson.Result, bool) {
	var last gjson.Result
	var found bool
	arr.ForEach(func(_, item gjson.Result) bool {
		last = item
		found = true
		return true
	})
	return last, found
}

func (collector moderationTextCollector) collectLastRoleMessage(messages gjson.Result, role string, parts *[]string, images *[]string) {
	if !messages.IsArray() {
		return
	}
	last, ok := lastJSONArrayElement(messages)
	if !ok {
		return
	}
	if strings.ToLower(strings.TrimSpace(last.Get("role").String())) != role {
		return
	}
	var candidate []string
	var candidateKeywords []string
	var candidateImages []string
	sub := moderationTextCollector{filterReminders: collector.filterReminders}
	if collector.keywordParts != nil {
		sub.keywordParts = &candidateKeywords
	}
	var candidateImagesPtr *[]string
	if images != nil {
		candidateImagesPtr = &candidateImages
	}
	sub.collectContentValue(last.Get("content"), &candidate, candidateImagesPtr)
	hasText := normalizeContentModerationText(strings.Join(candidate, "\n")) != "" ||
		(len(candidateKeywords) > 0 && normalizeContentModerationText(strings.Join(candidateKeywords, "\n")) != "")
	if !hasText && len(candidateImages) == 0 {
		return
	}
	*parts = append(*parts, candidate...)
	if collector.keywordParts != nil && len(candidateKeywords) > 0 {
		*collector.keywordParts = append(*collector.keywordParts, candidateKeywords...)
	}
	if images != nil {
		*images = append(*images, candidateImages...)
	}
}

func (collector moderationTextCollector) collectLastAnthropicUserMessage(messages gjson.Result, parts *[]string, images *[]string) {
	if !messages.IsArray() {
		return
	}
	// Anthropic requests may append a system message after the user turn. It
	// does not represent a new model/tool turn, so retain the latest user
	// content while continuing to reject assistant/tool-ended loops.
	var lastNonSystem gjson.Result
	var lastRole string
	var found bool
	messages.ForEach(func(_, item gjson.Result) bool {
		r := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
		if r == "system" {
			return true
		}
		lastNonSystem = item
		lastRole = r
		found = true
		return true
	})
	if !found || lastRole != "user" {
		return
	}
	var candidate []string
	var candidateKeywords []string
	var candidateImages []string
	sub := moderationTextCollector{filterReminders: collector.filterReminders}
	if collector.keywordParts != nil {
		sub.keywordParts = &candidateKeywords
	}
	var candidateImagesPtr *[]string
	if images != nil {
		candidateImagesPtr = &candidateImages
	}
	sub.collectAnthropicUserContentValue(lastNonSystem.Get("content"), &candidate, candidateImagesPtr)
	hasText := normalizeContentModerationText(strings.Join(candidate, "\n")) != "" ||
		(len(candidateKeywords) > 0 && normalizeContentModerationText(strings.Join(candidateKeywords, "\n")) != "")
	if !hasText && len(candidateImages) == 0 {
		return
	}
	*parts = append(*parts, candidate...)
	if collector.keywordParts != nil && len(candidateKeywords) > 0 {
		*collector.keywordParts = append(*collector.keywordParts, candidateKeywords...)
	}
	if images != nil {
		*images = append(*images, candidateImages...)
	}
}

func (collector moderationTextCollector) collectAnthropicUserContentValue(value gjson.Result, parts *[]string, images *[]string) {
	switch {
	case !value.Exists():
		return
	case value.Type == gjson.String:
		raw := value.String()
		if !collector.filterReminders || !isAnthropicSystemReminderText(raw) {
			collector.addModerationText(parts, raw)
		} else if collector.keywordParts != nil {
			collector.addKeywordOnlyText(raw)
		}
	case value.IsArray():
		value.ForEach(func(_, item gjson.Result) bool {
			collector.collectAnthropicUserContentValue(item, parts, images)
			return true
		})
	case value.IsObject():
		typ := strings.ToLower(strings.TrimSpace(value.Get("type").String()))
		switch typ {
		case "", "text", "input_text", "message":
			if value.Get("text").Exists() {
				raw := value.Get("text").String()
				if !collector.filterReminders || !isAnthropicSystemReminderText(raw) {
					collector.addModerationText(parts, raw)
				} else if collector.keywordParts != nil {
					collector.addKeywordOnlyText(raw)
				}
			}
			if value.Get("content").Exists() {
				collector.collectAnthropicUserContentValue(value.Get("content"), parts, images)
			}
		case "image_url", "input_image", "image":
			collector.collectContentValue(value, parts, images)
		}
	}
}

func isAnthropicSystemReminderText(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "<system-reminder>")
}

func (collector moderationTextCollector) collectLastResponsesInput(input gjson.Result, parts *[]string, images *[]string) {
	switch {
	case !input.Exists():
		return
	case input.Type == gjson.String:
		collector.addModerationText(parts, input.String())
	case input.IsArray():
		last, ok := lastJSONArrayElement(input)
		if !ok {
			return
		}
		collector.collectSingleResponsesItem(last, !input.Get("1").Exists(), parts, images)
	case input.IsObject():
		collector.collectSingleResponsesItem(input, true, parts, images)
	}
}

func (collector moderationTextCollector) collectSingleResponsesItem(item gjson.Result, isSoleItem bool, parts *[]string, images *[]string) {
	role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
	if role != "user" && (role != "" || !isSoleItem) {
		return
	}
	var candidate []string
	var candidateKeywords []string
	var candidateImages []string
	sub := moderationTextCollector{filterReminders: collector.filterReminders}
	if collector.keywordParts != nil {
		sub.keywordParts = &candidateKeywords
	}
	var candidateImagesPtr *[]string
	if images != nil {
		candidateImagesPtr = &candidateImages
	}
	sub.collectContentValue(item.Get("content"), &candidate, candidateImagesPtr)
	if item.Get("type").String() == "input_text" || item.Get("text").Exists() {
		sub.collectContentValue(item, &candidate, candidateImagesPtr)
	}
	hasRawText := normalizeContentModerationText(strings.Join(candidate, "\n")) != "" ||
		(len(candidateKeywords) > 0 && normalizeContentModerationText(strings.Join(candidateKeywords, "\n")) != "")
	if !hasRawText && len(candidateImages) == 0 {
		if collector.filterReminders && collector.keywordParts == nil {
			rawCheck := moderationTextCollector{}
			var rawParts []string
			rawCheck.collectContentValue(item.Get("content"), &rawParts, nil)
			if item.Get("type").String() == "input_text" || item.Get("text").Exists() {
				rawCheck.collectContentValue(item, &rawParts, nil)
			}
			hasRawText = normalizeContentModerationText(strings.Join(rawParts, "\n")) != ""
		}
		if !hasRawText {
			return
		}
	}
	*parts = append(*parts, candidate...)
	if collector.keywordParts != nil && len(candidateKeywords) > 0 {
		*collector.keywordParts = append(*collector.keywordParts, candidateKeywords...)
	}
	if images != nil && len(candidateImages) > 0 {
		*images = append(*images, candidateImages...)
	}
}

func (collector moderationTextCollector) collectLastGeminiContent(contents gjson.Result, parts *[]string, images *[]string) {
	if !contents.IsArray() {
		return
	}
	last, ok := lastJSONArrayElement(contents)
	if !ok {
		return
	}
	role := strings.ToLower(strings.TrimSpace(last.Get("role").String()))
	if role != "user" {
		return
	}
	var candidate []string
	var candidateKeywords []string
	var candidateImages []string
	sub := moderationTextCollector{filterReminders: collector.filterReminders}
	if collector.keywordParts != nil {
		sub.keywordParts = &candidateKeywords
	}
	var candidateImagesPtr *[]string
	if images != nil {
		candidateImagesPtr = &candidateImages
	}
	if arr := last.Get("parts"); arr.IsArray() {
		arr.ForEach(func(_, part gjson.Result) bool {
			sub.addModerationText(&candidate, part.Get("text").String())
			if candidateImagesPtr != nil {
				addGeminiModerationImage(candidateImagesPtr, part)
			}
			return true
		})
	}
	hasText := normalizeContentModerationText(strings.Join(candidate, "\n")) != "" ||
		(len(candidateKeywords) > 0 && normalizeContentModerationText(strings.Join(candidateKeywords, "\n")) != "")
	if !hasText && len(candidateImages) == 0 {
		return
	}
	*parts = append(*parts, candidate...)
	if collector.keywordParts != nil && len(candidateKeywords) > 0 {
		*collector.keywordParts = append(*collector.keywordParts, candidateKeywords...)
	}
	if images != nil {
		*images = append(*images, candidateImages...)
	}
}

func (collector moderationTextCollector) collectContentValue(value gjson.Result, parts *[]string, images *[]string) {
	switch {
	case !value.Exists():
		return
	case value.Type == gjson.String:
		collector.addModerationText(parts, value.String())
	case value.IsArray():
		value.ForEach(func(_, item gjson.Result) bool {
			collector.collectContentValue(item, parts, images)
			return true
		})
	case value.IsObject():
		typ := strings.ToLower(strings.TrimSpace(value.Get("type").String()))
		if images != nil {
			addModerationImage(images, value.Get("image_url.url").String())
			addModerationImage(images, value.Get("image_url").String())
			addModerationImage(images, value.Get("url").String())
			// Anthropic URL image sources ({"type":"url","url":...}) are forwarded
			// upstream as-is, so they must be moderated like any other image URL.
			addModerationImage(images, value.Get("source.url").String())
			addModerationImageData(images, value.Get("source.media_type").String(), value.Get("source.data").String())
			addModerationImageData(images, value.Get("source.mediaType").String(), value.Get("source.data").String())
			addModerationImageData(images, value.Get("media_type").String(), value.Get("data").String())
			addModerationImageData(images, value.Get("mime_type").String(), value.Get("data").String())
			addModerationImageData(images, value.Get("mimeType").String(), value.Get("data").String())
			addModerationImage(images, value.Get("source.data").String())
			addModerationImage(images, value.Get("data").String())
			addModerationImage(images, value.Get("base64").String())
		}
		switch typ {
		case "", "text", "input_text", "message":
			if value.Get("text").Exists() {
				collector.addModerationText(parts, value.Get("text").String())
			}
			if value.Get("content").Exists() {
				collector.collectContentValue(value.Get("content"), parts, images)
			}
		case "image_url", "input_image", "image":
		}
	}
}

func addGeminiModerationImage(images *[]string, part gjson.Result) {
	if inlineData := part.Get("inline_data"); inlineData.IsObject() {
		mimeType := strings.TrimSpace(inlineData.Get("mime_type").String())
		data := strings.TrimSpace(inlineData.Get("data").String())
		if mimeType != "" && data != "" {
			addModerationImage(images, fmt.Sprintf("data:%s;base64,%s", mimeType, data))
		}
	}
	if inlineData := part.Get("inlineData"); inlineData.IsObject() {
		mimeType := strings.TrimSpace(inlineData.Get("mimeType").String())
		data := strings.TrimSpace(inlineData.Get("data").String())
		if mimeType != "" && data != "" {
			addModerationImage(images, fmt.Sprintf("data:%s;base64,%s", mimeType, data))
		}
	}
	addModerationImage(images, part.Get("file_data.file_uri").String())
	addModerationImage(images, part.Get("fileData.fileUri").String())
}

func addModerationImageData(images *[]string, mimeType string, data string) {
	mimeType = strings.TrimSpace(mimeType)
	data = strings.TrimSpace(data)
	if mimeType == "" || data == "" {
		return
	}
	addModerationImage(images, fmt.Sprintf("data:%s;base64,%s", mimeType, data))
}

func addModerationImage(images *[]string, image string) {
	image = strings.TrimSpace(image)
	if image == "" {
		return
	}
	if strings.HasPrefix(image, "data:") || strings.HasPrefix(image, "http://") || strings.HasPrefix(image, "https://") {
		*images = append(*images, image)
	}
}

func normalizeModerationImages(images []string) []string {
	out := make([]string, 0, len(images))
	seen := make(map[string]struct{}, len(images))
	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}
		if _, ok := seen[image]; ok {
			continue
		}
		seen[image] = struct{}{}
		out = append(out, image)
	}
	return out
}

func limitContentModerationImages(images []string) []string {
	if len(images) <= maxContentModerationInputImages {
		return images
	}
	idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(images))))
	if err != nil {
		return images[:maxContentModerationInputImages]
	}
	return []string{images[int(idx.Int64())]}
}

// codexAmbientSuggestionPolicyMarker 是 Codex ambient-suggestion 安全分类器提示词的固定
// 特征串。这类请求虽然以 role=="user" 发出，但内容是平台自身下发的安全策略文档，
// 不是终端用户输入，需要在关键词/API 审计前排除，否则策略文档里列举的违规内容示例
// （如 webshell、ransomware）会被当成用户请求命中拦截。
const codexAmbientSuggestionPolicyMarker = "expert at upholding safety and compliance standards for Codex ambient suggestions"

func isCodexAmbientSuggestionPolicyText(text string) bool {
	return strings.Contains(text, codexAmbientSuggestionPolicyMarker)
}

// IsInjectedPlatformPrompt 判断一段文本是平台自身注入的上下文而非终端用户输入。
// 会话数据留存的预览提取复用它，避免同一份特征串在两个包里各写一遍而后漂移。
func IsInjectedPlatformPrompt(text string) bool {
	return isCodexAmbientSuggestionPolicyText(text)
}

func (collector moderationTextCollector) addKeywordOnlyText(text string) {
	if collector.keywordParts == nil {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	*collector.keywordParts = append(*collector.keywordParts, text)
}

func (collector moderationTextCollector) addModerationText(parts *[]string, text string) {
	text = strings.TrimSpace(text)
	if text == "" || isCodexAmbientSuggestionPolicyText(text) {
		return
	}
	if collector.keywordParts != nil {
		*collector.keywordParts = append(*collector.keywordParts, text)
	}
	if collector.filterReminders && strings.Contains(text, "<system-reminder>") {
		return
	}
	*parts = append(*parts, text)
}

func normalizeContentModerationText(text string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
}
