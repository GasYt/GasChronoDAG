// Package proxy 实现 ChronoDAG 多协议透明 HTTP/SSE 拦截代理：
// 原生解析 OpenAI/vLLM、Anthropic 与 Gemini 三大在线推理协议（含流式 SSE 帧聚合与首字 TTFT 计时），
// 支持 RECORD（实时录制）、REPLAY（零 Token 离线确定性回放）与 FORK（反事实变异平行宇宙分叉）三种模式。
package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/chronodag/chronodag/pkg/schema"
)

// DetectProvider 根据请求 URL 路径与 HTTP 头自动识别上游大模型协议栈。
func DetectProvider(path string, headers map[string]string) string {
	lowerPath := strings.ToLower(path)
	switch {
	case strings.Contains(lowerPath, "/v1/messages") || strings.Contains(lowerPath, "/anthropic/"):
		return schema.ProviderAnthropic
	case strings.Contains(lowerPath, ":generatecontent") ||
		strings.Contains(lowerPath, ":streamgeneratecontent") ||
		strings.Contains(lowerPath, "/v1beta/models/") ||
		strings.Contains(lowerPath, "/gemini/"):
		return schema.ProviderGemini
	case strings.Contains(lowerPath, "/vllm/"):
		return schema.ProviderVLLM
	}
	if headers != nil {
		if headers["anthropic-version"] != "" || headers["x-api-key"] != "" && strings.Contains(lowerPath, "messages") {
			return schema.ProviderAnthropic
		}
		if strings.EqualFold(headers["x-chronodag-provider"], schema.ProviderVLLM) {
			return schema.ProviderVLLM
		}
	}
	return schema.ProviderOpenAI
}

// ParsedRequest 保存从不同协议原始 JSON 请求体中解码出的统一快照及是否启用流式 SSE。
type ParsedRequest struct {
	Provider string
	Stream   bool
	Snapshot *schema.LLMSnapshot
	RawMap   map[string]any
}

// ParseLLMRequest 解析 OpenAI / Anthropic / Gemini 协议请求体并归一化为 schema.LLMSnapshot。
func ParseLLMRequest(path string, headers map[string]string, body []byte) (*ParsedRequest, error) {
	provider := DetectProvider(path, headers)
	var raw map[string]any
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, fmt.Errorf("proxy: invalid JSON request body: %w", err)
		}
	} else {
		raw = make(map[string]any)
	}

	stream, _ := raw["stream"].(bool)
	if strings.Contains(strings.ToLower(path), ":streamgeneratecontent") {
		stream = true
	}

	snap := &schema.LLMSnapshot{
		Provider: provider,
		Model:    asString(raw["model"]),
	}

	switch provider {
	case schema.ProviderAnthropic:
		parseAnthropicRequest(raw, snap)
	case schema.ProviderGemini:
		if snap.Model == "" {
			snap.Model = extractGeminiModelFromPath(path)
		}
		parseGeminiRequest(raw, snap)
	default:
		parseOpenAIRequest(raw, snap)
	}

	return &ParsedRequest{
		Provider: provider,
		Stream:   stream,
		Snapshot: snap,
		RawMap:   raw,
	}, nil
}

func parseOpenAIRequest(raw map[string]any, snap *schema.LLMSnapshot) {
	// 解析 tools: [{"type":"function","function":{"name":...,"description":...,"parameters":...}}]
	if toolsArr, ok := raw["tools"].([]any); ok {
		for _, item := range toolsArr {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if fn, ok := tm["function"].(map[string]any); ok {
				td := schema.ToolDef{
					Name:        asString(fn["name"]),
					Description: asString(fn["description"]),
				}
				if params, ok := fn["parameters"].(map[string]any); ok {
					td.Schema = params
				}
				snap.Tools = append(snap.Tools, td)
			} else if name := asString(tm["name"]); name != "" {
				td := schema.ToolDef{
					Name:        name,
					Description: asString(tm["description"]),
				}
				if params, ok := tm["parameters"].(map[string]any); ok {
					td.Schema = params
				}
				snap.Tools = append(snap.Tools, td)
			}
		}
	}

	// 解析 messages（将前导 system/developer 消息提取合并至 SystemPrompt，其余保留在 Messages）
	if msgsArr, ok := raw["messages"].([]any); ok {
		var sysParts []string
		leadingSystem := true
		for _, item := range msgsArr {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(asString(mm["role"]))
			content := extractFlexibleContent(mm["content"])
			if leadingSystem && (role == "system" || role == "developer") {
				sysParts = append(sysParts, content)
				continue
			}
			leadingSystem = false

			// 若 assistant 消息携带 tool_calls，且 content 为空，可将调用摘要补入 content 以保证 IR 完整可见
			if role == "assistant" {
				if tcs, ok := mm["tool_calls"].([]any); ok && len(tcs) > 0 && content == "" {
					content = summarizeOpenAIToolCalls(tcs)
				}
			}

			snap.Messages = append(snap.Messages, schema.Message{
				Role:       role,
				Content:    content,
				ToolCallID: asString(mm["tool_call_id"]),
				ToolName:   asString(mm["name"]),
			})
		}
		if len(sysParts) > 0 {
			snap.SystemPrompt = strings.Join(sysParts, "\n")
		}
	}
}

func parseAnthropicRequest(raw map[string]any, snap *schema.LLMSnapshot) {
	snap.SystemPrompt = extractFlexibleContent(raw["system"])

	if toolsArr, ok := raw["tools"].([]any); ok {
		for _, item := range toolsArr {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			td := schema.ToolDef{
				Name:        asString(tm["name"]),
				Description: asString(tm["description"]),
			}
			if schemaMap, ok := tm["input_schema"].(map[string]any); ok {
				td.Schema = schemaMap
			}
			snap.Tools = append(snap.Tools, td)
		}
	}

	if msgsArr, ok := raw["messages"].([]any); ok {
		for _, item := range msgsArr {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(asString(mm["role"]))
			if blocks, ok := mm["content"].([]any); ok {
				var textParts []string
				for _, blk := range blocks {
					bm, ok := blk.(map[string]any)
					if !ok {
						continue
					}
					switch asString(bm["type"]) {
					case "text":
						textParts = append(textParts, asString(bm["text"]))
					case "tool_result":
						snap.Messages = append(snap.Messages, schema.Message{
							Role:       "tool",
							ToolCallID: asString(bm["tool_use_id"]),
							ToolName:   asString(bm["name"]),
							Content:    extractFlexibleContent(bm["content"]),
						})
					case "tool_use":
						inBytes, _ := json.Marshal(bm["input"])
						textParts = append(textParts, fmt.Sprintf("[tool_use name=%s id=%s input=%s]",
							asString(bm["name"]), asString(bm["id"]), string(inBytes)))
					}
				}
				if len(textParts) > 0 {
					snap.Messages = append(snap.Messages, schema.Message{
						Role:    role,
						Content: strings.Join(textParts, "\n"),
					})
				}
			} else {
				snap.Messages = append(snap.Messages, schema.Message{
					Role:    role,
					Content: extractFlexibleContent(mm["content"]),
				})
			}
		}
	}
}

func parseGeminiRequest(raw map[string]any, snap *schema.LLMSnapshot) {
	if sysInst, ok := raw["systemInstruction"].(map[string]any); ok {
		snap.SystemPrompt = extractGeminiPartsText(sysInst["parts"])
	} else if sysInst2, ok := raw["system_instruction"].(map[string]any); ok {
		snap.SystemPrompt = extractGeminiPartsText(sysInst2["parts"])
	}

	if toolsArr, ok := raw["tools"].([]any); ok {
		for _, item := range toolsArr {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			decls, _ := tm["functionDeclarations"].([]any)
			if len(decls) == 0 {
				decls, _ = tm["function_declarations"].([]any)
			}
			for _, d := range decls {
				dm, ok := d.(map[string]any)
				if !ok {
					continue
				}
				td := schema.ToolDef{
					Name:        asString(dm["name"]),
					Description: asString(dm["description"]),
				}
				if p, ok := dm["parameters"].(map[string]any); ok {
					td.Schema = p
				}
				snap.Tools = append(snap.Tools, td)
			}
		}
	}

	if contents, ok := raw["contents"].([]any); ok {
		for _, c := range contents {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(asString(cm["role"]))
			if role == "model" {
				role = "assistant"
			}
			if role == "" {
				role = "user"
			}
			parts, _ := cm["parts"].([]any)
			var textBuf []string
			for _, p := range parts {
				pm, ok := p.(map[string]any)
				if !ok {
					continue
				}
				if txt, ok := pm["text"].(string); ok {
					textBuf = append(textBuf, txt)
				} else if fr, ok := pm["functionResponse"].(map[string]any); ok {
					respBytes, _ := json.Marshal(fr["response"])
					snap.Messages = append(snap.Messages, schema.Message{
						Role:     "tool",
						ToolName: asString(fr["name"]),
						Content:  string(respBytes),
					})
				} else if fc, ok := pm["functionCall"].(map[string]any); ok {
					argBytes, _ := json.Marshal(fc["args"])
					textBuf = append(textBuf, fmt.Sprintf("[functionCall name=%s args=%s]", asString(fc["name"]), string(argBytes)))
				}
			}
			if len(textBuf) > 0 {
				snap.Messages = append(snap.Messages, schema.Message{
					Role:    role,
					Content: strings.Join(textBuf, "\n"),
				})
			}
		}
	}
}

// ParseLLMResponse 从非流式 JSON 或流式 SSE 字节流中提取模型生成文本、工具调用及 Token 用量，写回 snap。
func ParseLLMResponse(provider string, isSSE bool, respBytes []byte, snap *schema.LLMSnapshot) {
	if snap == nil || len(respBytes) == 0 {
		return
	}
	if isSSE || bytes.Contains(respBytes, []byte("data:")) && !bytes.HasPrefix(bytes.TrimSpace(respBytes), []byte("{")) {
		parseSSEResponse(provider, respBytes, snap)
		return
	}

	var raw map[string]any
	if err := json.Unmarshal(respBytes, &raw); err != nil {
		snap.ResponseText = string(respBytes)
		return
	}

	switch provider {
	case schema.ProviderAnthropic:
		parseAnthropicResponseMap(raw, snap)
	case schema.ProviderGemini:
		parseGeminiResponseMap(raw, snap)
	default:
		parseOpenAIResponseMap(raw, snap)
	}
}

func parseOpenAIResponseMap(raw map[string]any, snap *schema.LLMSnapshot) {
	if model := asString(raw["model"]); model != "" && snap.Model == "" {
		snap.Model = model
	}
	if choices, ok := raw["choices"].([]any); ok && len(choices) > 0 {
		if c0, ok := choices[0].(map[string]any); ok {
			if msg, ok := c0["message"].(map[string]any); ok {
				snap.ResponseText = extractFlexibleContent(msg["content"])
				if tcs, ok := msg["tool_calls"].([]any); ok {
					for _, tc := range tcs {
						tcm, ok := tc.(map[string]any)
						if !ok {
							continue
						}
						fn, _ := tcm["function"].(map[string]any)
						snap.ToolCalls = append(snap.ToolCalls, schema.ToolCall{
							ID:        asString(tcm["id"]),
							Name:      asString(fn["name"]),
							Arguments: asString(fn["arguments"]),
						})
					}
				}
			}
		}
	}
	if usage, ok := raw["usage"].(map[string]any); ok {
		snap.InputTokens = asInt(usage["prompt_tokens"])
		snap.OutputTokens = asInt(usage["completion_tokens"])
		if details, ok := usage["prompt_tokens_details"].(map[string]any); ok {
			snap.CachedTokens = asInt(details["cached_tokens"])
		}
	}
}

func parseAnthropicResponseMap(raw map[string]any, snap *schema.LLMSnapshot) {
	if model := asString(raw["model"]); model != "" && snap.Model == "" {
		snap.Model = model
	}
	if blocks, ok := raw["content"].([]any); ok {
		var texts []string
		for _, blk := range blocks {
			bm, ok := blk.(map[string]any)
			if !ok {
				continue
			}
			switch asString(bm["type"]) {
			case "text":
				texts = append(texts, asString(bm["text"]))
			case "tool_use":
				inBytes, _ := json.Marshal(bm["input"])
				snap.ToolCalls = append(snap.ToolCalls, schema.ToolCall{
					ID:        asString(bm["id"]),
					Name:      asString(bm["name"]),
					Arguments: string(inBytes),
				})
			}
		}
		snap.ResponseText = strings.Join(texts, "")
	}
	if usage, ok := raw["usage"].(map[string]any); ok {
		inTok := asInt(usage["input_tokens"])
		cacheRead := asInt(usage["cache_read_input_tokens"])
		cacheCreate := asInt(usage["cache_creation_input_tokens"])
		snap.InputTokens = inTok + cacheRead + cacheCreate
		snap.CachedTokens = cacheRead
		snap.OutputTokens = asInt(usage["output_tokens"])
	}
}

func parseGeminiResponseMap(raw map[string]any, snap *schema.LLMSnapshot) {
	if cands, ok := raw["candidates"].([]any); ok && len(cands) > 0 {
		if c0, ok := cands[0].(map[string]any); ok {
			if content, ok := c0["content"].(map[string]any); ok {
				if parts, ok := content["parts"].([]any); ok {
					var texts []string
					for idx, p := range parts {
						pm, ok := p.(map[string]any)
						if !ok {
							continue
						}
						if txt, ok := pm["text"].(string); ok {
							texts = append(texts, txt)
						}
						if fc, ok := pm["functionCall"].(map[string]any); ok {
							argsBytes, _ := json.Marshal(fc["args"])
							snap.ToolCalls = append(snap.ToolCalls, schema.ToolCall{
								ID:        fmt.Sprintf("gemini_call_%d", idx),
								Name:      asString(fc["name"]),
								Arguments: string(argsBytes),
							})
						}
					}
					snap.ResponseText += strings.Join(texts, "")
				}
			}
		}
	}
	if meta, ok := raw["usageMetadata"].(map[string]any); ok {
		snap.InputTokens = asInt(meta["promptTokenCount"])
		snap.OutputTokens = asInt(meta["candidatesTokenCount"])
		snap.CachedTokens = asInt(meta["cachedContentTokenCount"])
	}
}

func parseSSEResponse(provider string, respBytes []byte, snap *schema.LLMSnapshot) {
	lines := strings.Split(string(respBytes), "\n")
	var textBuilder strings.Builder

	type toolCallAcc struct {
		id   string
		name string
		args strings.Builder
	}
	tcByIdx := make(map[int]*toolCallAcc)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var evt map[string]any
		if err := json.Unmarshal([]byte(payload), &evt); err != nil {
			continue
		}

		switch provider {
		case schema.ProviderAnthropic:
			evtType := asString(evt["type"])
			switch evtType {
			case "message_start":
				if msg, ok := evt["message"].(map[string]any); ok {
					parseAnthropicResponseMap(msg, snap)
				}
			case "content_block_start":
				idx := asInt(evt["index"])
				if cb, ok := evt["content_block"].(map[string]any); ok && asString(cb["type"]) == "tool_use" {
					tcByIdx[idx] = &toolCallAcc{id: asString(cb["id"]), name: asString(cb["name"])}
				}
			case "content_block_delta":
				idx := asInt(evt["index"])
				if delta, ok := evt["delta"].(map[string]any); ok {
					switch asString(delta["type"]) {
					case "text_delta":
						textBuilder.WriteString(asString(delta["text"]))
					case "input_json_delta":
						if acc, ok := tcByIdx[idx]; ok {
							acc.args.WriteString(asString(delta["partial_json"]))
						}
					}
				}
			case "message_delta":
				if usage, ok := evt["usage"].(map[string]any); ok {
					if out := asInt(usage["output_tokens"]); out > 0 {
						snap.OutputTokens = out
					}
				}
			}

		case schema.ProviderGemini:
			parseGeminiResponseMap(evt, snap)

		default: // OpenAI / vLLM SSE chunk
			if choices, ok := evt["choices"].([]any); ok && len(choices) > 0 {
				if c0, ok := choices[0].(map[string]any); ok {
					if delta, ok := c0["delta"].(map[string]any); ok {
						if txt, ok := delta["content"].(string); ok {
							textBuilder.WriteString(txt)
						}
						if tcs, ok := delta["tool_calls"].([]any); ok {
							for _, tcItem := range tcs {
								tcm, ok := tcItem.(map[string]any)
								if !ok {
									continue
								}
								idx := asInt(tcm["index"])
								acc, exists := tcByIdx[idx]
								if !exists {
									acc = &toolCallAcc{}
									tcByIdx[idx] = acc
								}
								if id := asString(tcm["id"]); id != "" {
									acc.id = id
								}
								if fn, ok := tcm["function"].(map[string]any); ok {
									if name := asString(fn["name"]); name != "" {
										acc.name = name
									}
									acc.args.WriteString(asString(fn["arguments"]))
								}
							}
						}
					}
				}
			}
			if usage, ok := evt["usage"].(map[string]any); ok {
				if in := asInt(usage["prompt_tokens"]); in > 0 {
					snap.InputTokens = in
				}
				if out := asInt(usage["completion_tokens"]); out > 0 {
					snap.OutputTokens = out
				}
			}
		}
	}

	if provider != schema.ProviderGemini {
		snap.ResponseText = textBuilder.String()
	}
	if len(tcByIdx) > 0 {
		indices := make([]int, 0, len(tcByIdx))
		for k := range tcByIdx {
			indices = append(indices, k)
		}
		sort.Ints(indices)
		for _, k := range indices {
			acc := tcByIdx[k]
			snap.ToolCalls = append(snap.ToolCalls, schema.ToolCall{
				ID:        acc.id,
				Name:      acc.name,
				Arguments: acc.args.String(),
			})
		}
	}
}

// SynthesizeWireResponse 根据已录制的 LLMSnapshot 合成目标协议（JSON 或 SSE）的标准响应字节流，供零 Token 确定性回放。
func SynthesizeWireResponse(provider string, stream bool, snap *schema.LLMSnapshot) (contentType string, payload []byte) {
	if snap == nil {
		snap = &schema.LLMSnapshot{Provider: provider}
	}
	model := snap.Model
	if model == "" {
		model = "chronodag-replay-model"
	}

	if stream {
		switch provider {
		case schema.ProviderAnthropic:
			var sb strings.Builder
			startEvt, _ := json.Marshal(map[string]any{
				"type": "message_start",
				"message": map[string]any{
					"id": "msg_replay", "type": "message", "role": "assistant", "model": model,
					"usage": map[string]any{"input_tokens": snap.InputTokens, "cache_read_input_tokens": snap.CachedTokens, "output_tokens": 0},
				},
			})
			sb.WriteString("event: message_start\ndata: " + string(startEvt) + "\n\n")
			deltaEvt, _ := json.Marshal(map[string]any{
				"type": "content_block_delta", "index": 0,
				"delta": map[string]any{"type": "text_delta", "text": snap.ResponseText},
			})
			sb.WriteString("event: content_block_delta\ndata: " + string(deltaEvt) + "\n\n")
			stopEvt, _ := json.Marshal(map[string]any{
				"type": "message_delta",
				"delta": map[string]any{"stop_reason": "end_turn"},
				"usage": map[string]any{"output_tokens": snap.OutputTokens},
			})
			sb.WriteString("event: message_delta\ndata: " + string(stopEvt) + "\n\n")
			sb.WriteString("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			return "text/event-stream", []byte(sb.String())

		case schema.ProviderGemini:
			chunk, _ := json.Marshal(buildGeminiResponseObject(snap))
			return "text/event-stream", []byte("data: " + string(chunk) + "\n\n")

		default: // OpenAI / vLLM SSE
			delta := map[string]any{"role": "assistant", "content": snap.ResponseText}
			if len(snap.ToolCalls) > 0 {
				tcs := make([]map[string]any, len(snap.ToolCalls))
				for i, tc := range snap.ToolCalls {
					tcs[i] = map[string]any{
						"index": i,
						"id":    tc.ID,
						"type":  "function",
						"function": map[string]any{
							"name":      tc.Name,
							"arguments": tc.Arguments,
						},
					}
				}
				delta["tool_calls"] = tcs
			}
			chunkObj := map[string]any{
				"id":      "chatcmpl-chronodag-replay",
				"object":  "chat.completion.chunk",
				"model":   model,
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": "stop"}},
				"usage": map[string]any{
					"prompt_tokens":     snap.InputTokens,
					"completion_tokens": snap.OutputTokens,
					"total_tokens":      snap.InputTokens + snap.OutputTokens,
				},
			}
			chunkBytes, _ := json.Marshal(chunkObj)
			return "text/event-stream", []byte("data: " + string(chunkBytes) + "\n\ndata: [DONE]\n\n")
		}
	}

	switch provider {
	case schema.ProviderAnthropic:
		contentBlocks := make([]map[string]any, 0, 1+len(snap.ToolCalls))
		if snap.ResponseText != "" || len(snap.ToolCalls) == 0 {
			contentBlocks = append(contentBlocks, map[string]any{
				"type": "text",
				"text": snap.ResponseText,
			})
		}
		for _, tc := range snap.ToolCalls {
			var inputObj any = map[string]any{}
			_ = json.Unmarshal([]byte(tc.Arguments), &inputObj)
			contentBlocks = append(contentBlocks, map[string]any{
				"type":  "tool_use",
				"id":    tc.ID,
				"name":  tc.Name,
				"input": inputObj,
			})
		}
		resp := map[string]any{
			"id":          "msg_chronodag_replay",
			"type":        "message",
			"role":        "assistant",
			"model":       model,
			"content":     contentBlocks,
			"stop_reason": "end_turn",
			"usage": map[string]any{
				"input_tokens":            maxZeroInt(snap.InputTokens - snap.CachedTokens),
				"cache_read_input_tokens": snap.CachedTokens,
				"output_tokens":           snap.OutputTokens,
			},
		}
		b, _ := json.Marshal(resp)
		return "application/json", b

	case schema.ProviderGemini:
		b, _ := json.Marshal(buildGeminiResponseObject(snap))
		return "application/json", b

	default: // OpenAI / vLLM JSON
		msg := map[string]any{
			"role":    "assistant",
			"content": snap.ResponseText,
		}
		if len(snap.ToolCalls) > 0 {
			tcs := make([]map[string]any, len(snap.ToolCalls))
			for i, tc := range snap.ToolCalls {
				tcs[i] = map[string]any{
					"id":   tc.ID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": tc.Arguments,
					},
				}
			}
			msg["tool_calls"] = tcs
		}
		resp := map[string]any{
			"id":     "chatcmpl-chronodag-replay",
			"object": "chat.completion",
			"model":  model,
			"choices": []map[string]any{
				{"index": 0, "message": msg, "finish_reason": "stop"},
			},
			"usage": map[string]any{
				"prompt_tokens":     snap.InputTokens,
				"completion_tokens": snap.OutputTokens,
				"total_tokens":      snap.InputTokens + snap.OutputTokens,
				"prompt_tokens_details": map[string]any{
					"cached_tokens": snap.CachedTokens,
				},
			},
		}
		b, _ := json.Marshal(resp)
		return "application/json", b
	}
}

// RewriteWireRequestWithSnapshot 将经变异或上下文编译后的 LLMSnapshot 回写至原始协议 JSON 请求体。
func RewriteWireRequestWithSnapshot(provider string, raw map[string]any, snap *schema.LLMSnapshot) ([]byte, error) {
	out := make(map[string]any, len(raw)+4)
	for k, v := range raw {
		out[k] = v
	}
	if snap.Model != "" && provider != schema.ProviderGemini {
		out["model"] = snap.Model
	}

	switch provider {
	case schema.ProviderAnthropic:
		if snap.SystemPrompt != "" {
			out["system"] = snap.SystemPrompt
		}
		if len(snap.Tools) > 0 {
			tools := make([]map[string]any, len(snap.Tools))
			for i, t := range snap.Tools {
				tools[i] = map[string]any{
					"name":         t.Name,
					"description":  t.Description,
					"input_schema": t.Schema,
				}
			}
			out["tools"] = tools
		}
		msgs := make([]map[string]any, 0, len(snap.Messages))
		for _, m := range snap.Messages {
			if m.Role == "tool" && m.ToolCallID != "" {
				msgs = append(msgs, map[string]any{
					"role": "user",
					"content": []map[string]any{{
						"type":        "tool_result",
						"tool_use_id": m.ToolCallID,
						"content":     m.Content,
					}},
				})
			} else {
				role := m.Role
				if role != "user" && role != "assistant" {
					role = "user"
				}
				msgs = append(msgs, map[string]any{
					"role":    role,
					"content": m.Content,
				})
			}
		}
		out["messages"] = msgs

	case schema.ProviderGemini:
		if snap.SystemPrompt != "" {
			out["systemInstruction"] = map[string]any{
				"parts": []map[string]any{{"text": snap.SystemPrompt}},
			}
		}
		contents := make([]map[string]any, 0, len(snap.Messages))
		for _, m := range snap.Messages {
			gRole := "user"
			if m.Role == "assistant" {
				gRole = "model"
			}
			contents = append(contents, map[string]any{
				"role":  gRole,
				"parts": []map[string]any{{"text": m.Content}},
			})
		}
		out["contents"] = contents

	default: // OpenAI / vLLM
		if len(snap.Tools) > 0 {
			tools := make([]map[string]any, len(snap.Tools))
			for i, t := range snap.Tools {
				tools[i] = map[string]any{
					"type": "function",
					"function": map[string]any{
						"name":        t.Name,
						"description": t.Description,
						"parameters":  t.Schema,
					},
				}
			}
			out["tools"] = tools
		}
		msgs := make([]map[string]any, 0, 1+len(snap.Messages))
		if snap.SystemPrompt != "" {
			msgs = append(msgs, map[string]any{
				"role":    "system",
				"content": snap.SystemPrompt,
			})
		}
		for _, m := range snap.Messages {
			item := map[string]any{
				"role":    m.Role,
				"content": m.Content,
			}
			if m.ToolCallID != "" {
				item["tool_call_id"] = m.ToolCallID
			}
			if m.ToolName != "" {
				item["name"] = m.ToolName
			}
			msgs = append(msgs, item)
		}
		out["messages"] = msgs
	}

	return json.Marshal(out)
}

// FingerprintSnapshot 计算用于确定性回放索引的请求输入 SHA-256 指纹。
func FingerprintSnapshot(snap *schema.LLMSnapshot) string {
	h := sha256.New()
	if snap != nil {
		_, _ = h.Write([]byte(snap.Provider + "\x00" + snap.SystemPrompt + "\x00"))
		for _, m := range snap.Messages {
			_, _ = h.Write([]byte(m.Role + ":" + m.ToolName + ":" + m.Content + "\x00"))
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func buildGeminiResponseObject(snap *schema.LLMSnapshot) map[string]any {
	parts := make([]map[string]any, 0, 1+len(snap.ToolCalls))
	if snap.ResponseText != "" || len(snap.ToolCalls) == 0 {
		parts = append(parts, map[string]any{"text": snap.ResponseText})
	}
	for _, tc := range snap.ToolCalls {
		var argsObj any = map[string]any{}
		_ = json.Unmarshal([]byte(tc.Arguments), &argsObj)
		parts = append(parts, map[string]any{
			"functionCall": map[string]any{
				"name": tc.Name,
				"args": argsObj,
			},
		})
	}
	return map[string]any{
		"candidates": []map[string]any{{
			"content":      map[string]any{"role": "model", "parts": parts},
			"finishReason": "STOP",
		}},
		"usageMetadata": map[string]any{
			"promptTokenCount":        snap.InputTokens,
			"candidatesTokenCount":    snap.OutputTokens,
			"cachedContentTokenCount": snap.CachedTokens,
			"totalTokenCount":         snap.InputTokens + snap.OutputTokens,
		},
	}
}

func extractGeminiModelFromPath(path string) string {
	idx := strings.Index(path, "/models/")
	if idx < 0 {
		return "gemini-2.5-pro"
	}
	rest := path[idx+len("/models/"):]
	if colon := strings.IndexByte(rest, ':'); colon > 0 {
		return rest[:colon]
	}
	if slash := strings.IndexByte(rest, '/'); slash > 0 {
		return rest[:slash]
	}
	return rest
}

func extractFlexibleContent(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case []any:
		var parts []string
		for _, item := range val {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok {
					parts = append(parts, txt)
				}
			} else if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	default:
		if val == nil {
			return ""
		}
		b, _ := json.Marshal(val)
		return string(b)
	}
}

func extractGeminiPartsText(v any) string {
	arr, ok := v.([]any)
	if !ok {
		return ""
	}
	var out []string
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			if txt, ok := m["text"].(string); ok {
				out = append(out, txt)
			}
		}
	}
	return strings.Join(out, "\n")
}

func summarizeOpenAIToolCalls(tcs []any) string {
	var parts []string
	for _, item := range tcs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		parts = append(parts, fmt.Sprintf("[tool_call name=%s args=%s]", asString(fn["name"]), asString(fn["arguments"])))
	}
	return strings.Join(parts, " ")
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		val, _ := n.Int64()
		return int(val)
	}
	return 0
}

func maxZeroInt(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
