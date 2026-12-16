# Gemini 流式响应收尾

> Parent: [../index.md](../index.md)
> Audience: developer — 开发和演进项目的人或 agent
> Genre: feat — 功能的用途、形态与行为边界
> Visibility: public — 他人可读，避免写入本机环境
> Maintain: living — 持续更新，保持内容有效

Gemini 渠道可以先返回多个 `functionCall`，再单独发送带 `finishReason` 和 `usageMetadata` 的终帧。客户端需要收到结束标记才能确认这一轮工具调用完整。

- 经转换管线输出 Gemini `generateContent` 流时，即使候选没有 `content`，也保留结束原因和用量。只带用量的分片不表示响应结束。
- 以 `tool_calls` 结束时，补发已知名称但尚未收到参数的工具调用。已经发出的调用不重复发送。
- 若同一候选还有待发的推理签名，随终帧交付。没有要补发的内容时，保留 `content` 缺省的形式。
- 空字符串不表示结束。未收到结束标记时，仍由网关执行原有的流完整性检查。
- `tool_calls` 收尾时若非空参数仍是截断的 JSON，转换返回错误，避免客户端执行猜补的参数。
- [透传](passthrough.md)时，客户端收到原始事件，网关内部仍消费转换后的流以持久化响应和跟踪结束状态。

## 独立引用分片

- 渠道单独返回 `citationMetadata` 时，Gemini 客户端和聚合响应都应保留引用。[Gemini Developer API](https://github.com/googleapis/googleapis/blob/master/google/ai/generativelanguage/v1beta/citation.proto) 使用 `citationSources`，[Vertex AI](https://github.com/googleapis/googleapis/blob/master/google/cloud/aiplatform/v1/content.proto) 使用 `citations`，响应沿用上游字段名和区间。
- 同一候选可以同时包含 `groundingMetadata` 和原生引用。转换为统一消息时，按 URL 和区间合并两类来源，保留标题。`citationSources` 的字节偏移按已收到的正文换算为字符位置，例如「你好ABC」中的「ABC」从第 6 个字节偏移处开始，对应字符偏移 2。
- 多段正文的搜索引用按 `partIndex` 指定的段落起点换算。例如「你」和「ABC」两段各自的字节区间 `[0, 3)` 分别对应全文字符区间 `[0, 1)` 和 `[1, 4)`。
- 独立引用不会提前消耗待发签名。OpenAI 客户端也能收到与签名同帧的引用。
- 聚合时按候选分别收集引用，保留首次出现的顺序。完全相同的引用只保留一次，同一 URL 对应不同正文区间时分别保留。独立引用不表示流已结束。

## 维护与验证

- 上游 [#2713](https://github.com/looplj/axonhub/pull/2713)（`d6e638ad`）在渠道侧识别跨帧工具调用。回补 [#3201](https://github.com/looplj/axonhub/pull/3201)（`7d68fb0b`）保留独立的 `groundingMetadata` 和统一消息中的 `annotations`。两者都未覆盖向 Gemini 客户端发送无正文终帧的情况。
- fork 在 `llm/transformer/gemini/inbound_stream.go` 让独立终帧与带正文的终帧共用工具调用和签名收尾逻辑。
- `llm/transformer/gemini/inbound_stream_test.go` 覆盖三次工具调用后独立返回 `STOP` 和用量的双向转换，以及无参数调用、独立用量、待发签名和 `MAX_TOKENS`。
- `llm/transformer/gemini/` 下的 `model.go`、`outbound_convert.go`、`inbound_convert.go` 和 `aggregator.go` 负责原生引用的解析、转换与聚合。`internal/server/orchestrator/orchestrator_streaming_test.go` 核对 OpenAI 客户端、请求记录和渠道执行记录中的引用。
- Schema migration、data migration 和 fixture 变更均无。
