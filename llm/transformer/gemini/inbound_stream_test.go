package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/looplj/axonhub/llm"
	"github.com/looplj/axonhub/llm/httpclient"
	"github.com/looplj/axonhub/llm/internal/pkg/xtest"
	"github.com/looplj/axonhub/llm/streams"
	"github.com/looplj/axonhub/llm/transformer/shared"
)

func TestInboundTransformer_TransformStreamChunk(t *testing.T) {
	transformer := NewInboundTransformer()

	tests := []struct {
		name           string
		response       *llm.Response
		validateResult func(*testing.T, *httpclient.StreamEvent)
		expectedErr    bool
	}{
		{
			name:     "nil response returns nil",
			response: nil,
			validateResult: func(t *testing.T, event *httpclient.StreamEvent) {
				require.Nil(t, event)
			},
		},
		{
			name: "[DONE] marker returns nil event",
			response: &llm.Response{
				Object: "[DONE]",
			},
			validateResult: func(t *testing.T, event *httpclient.StreamEvent) {
				require.Nil(t, event)
			},
		},
		{
			name: "simple text response (streaming with Delta)",
			response: &llm.Response{
				ID:     "chatcmpl-123",
				Model:  "gemini-2.0-flash",
				Object: "chat.completion.chunk",
				Choices: []llm.Choice{
					{
						Index: 0,
						Delta: &llm.Message{
							Role: "assistant",
							Content: llm.MessageContent{
								Content: lo.ToPtr("Hello, world!"),
							},
						},
						FinishReason: lo.ToPtr("stop"),
					},
				},
			},
			validateResult: func(t *testing.T, event *httpclient.StreamEvent) {
				require.NotNil(t, event)
				require.NotEmpty(t, event.Data)

				var geminiResp GenerateContentResponse

				err := json.Unmarshal(event.Data, &geminiResp)
				require.NoError(t, err)
				require.Equal(t, "chatcmpl-123", geminiResp.ResponseID)
				require.Len(t, geminiResp.Candidates, 1)
				require.NotNil(t, geminiResp.Candidates[0].Content)
				require.Len(t, geminiResp.Candidates[0].Content.Parts, 1)
				require.Equal(t, "Hello, world!", geminiResp.Candidates[0].Content.Parts[0].Text)
			},
		},
		{
			name: "response with reasoning content (streaming with Delta)",
			response: &llm.Response{
				ID:     "chatcmpl-456",
				Model:  "gemini-2.0-flash-thinking",
				Object: "chat.completion.chunk",
				Choices: []llm.Choice{
					{
						Index: 0,
						Delta: &llm.Message{
							Role:             "assistant",
							ReasoningContent: lo.ToPtr("Let me think about this..."),
							Content: llm.MessageContent{
								Content: lo.ToPtr("The answer is 42."),
							},
						},
						FinishReason: lo.ToPtr("stop"),
					},
				},
			},
			validateResult: func(t *testing.T, event *httpclient.StreamEvent) {
				require.NotNil(t, event)

				var geminiResp GenerateContentResponse

				err := json.Unmarshal(event.Data, &geminiResp)
				require.NoError(t, err)
				require.Len(t, geminiResp.Candidates, 1)
				require.NotNil(t, geminiResp.Candidates[0].Content)

				// Should have thinking part and text part
				parts := geminiResp.Candidates[0].Content.Parts
				require.GreaterOrEqual(t, len(parts), 1)

				// Find thinking part
				var hasThinking, hasText bool

				for _, part := range parts {
					if part.Thought && part.Text == "Let me think about this..." {
						hasThinking = true
					}

					if !part.Thought && part.Text == "The answer is 42." {
						hasText = true
					}
				}

				require.True(t, hasThinking, "should have thinking part")
				require.True(t, hasText, "should have text part")
			},
		},
		{
			name: "response with tool calls (streaming with Delta)",
			response: &llm.Response{
				ID:     "chatcmpl-789",
				Model:  "gemini-2.0-flash",
				Object: "chat.completion.chunk",
				Choices: []llm.Choice{
					{
						Index: 0,
						Delta: &llm.Message{
							Role: "assistant",
							ToolCalls: []llm.ToolCall{
								{
									ID:   "call-123",
									Type: "function",
									Function: llm.FunctionCall{
										Name:      "get_weather",
										Arguments: `{"location":"Tokyo"}`,
									},
								},
							},
						},
						FinishReason: lo.ToPtr("tool_calls"),
					},
				},
			},
			validateResult: func(t *testing.T, event *httpclient.StreamEvent) {
				require.NotNil(t, event)

				var geminiResp GenerateContentResponse

				err := json.Unmarshal(event.Data, &geminiResp)
				require.NoError(t, err)
				require.Len(t, geminiResp.Candidates, 1)
				require.NotNil(t, geminiResp.Candidates[0].Content)

				// Find function call part
				var hasFunctionCall bool

				for _, part := range geminiResp.Candidates[0].Content.Parts {
					if part.FunctionCall != nil {
						hasFunctionCall = true

						require.Equal(t, "call-123", part.FunctionCall.ID)
						require.Equal(t, "get_weather", part.FunctionCall.Name)
						require.Equal(t, "Tokyo", part.FunctionCall.Args["location"])
					}
				}

				require.True(t, hasFunctionCall, "should have function call part")
			},
		},
		{
			name: "response with usage (streaming with Delta)",
			response: &llm.Response{
				ID:     "chatcmpl-usage",
				Model:  "gemini-2.0-flash",
				Object: "chat.completion.chunk",
				Choices: []llm.Choice{
					{
						Index: 0,
						Delta: &llm.Message{
							Role: "assistant",
							Content: llm.MessageContent{
								Content: lo.ToPtr("Test"),
							},
						},
						FinishReason: lo.ToPtr("stop"),
					},
				},
				Usage: &llm.Usage{
					PromptTokens:     10,
					CompletionTokens: 5,
					TotalTokens:      15,
				},
			},
			validateResult: func(t *testing.T, event *httpclient.StreamEvent) {
				require.NotNil(t, event)

				var geminiResp GenerateContentResponse

				err := json.Unmarshal(event.Data, &geminiResp)
				require.NoError(t, err)
				require.NotNil(t, geminiResp.UsageMetadata)
				require.Equal(t, int64(10), geminiResp.UsageMetadata.PromptTokenCount)
				require.Equal(t, int64(5), geminiResp.UsageMetadata.CandidatesTokenCount)
				require.Equal(t, int64(15), geminiResp.UsageMetadata.TotalTokenCount)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event, err := transformer.TransformStreamChunk(context.Background(), tt.response)

			if tt.expectedErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)

			if tt.validateResult != nil {
				tt.validateResult(t, event)
			}
		})
	}
}

func TestInboundTransformer_TransformStream(t *testing.T) {
	transformer := NewInboundTransformer()

	// Create test LLM responses
	responses := []*llm.Response{
		{
			ID:     "chatcmpl-stream-1",
			Model:  "gemini-2.0-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						Role: "assistant",
						Content: llm.MessageContent{
							Content: lo.ToPtr("Hello"),
						},
					},
				},
			},
		},
		{
			ID:     "chatcmpl-stream-1",
			Model:  "gemini-2.0-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						Content: llm.MessageContent{
							Content: lo.ToPtr(", world!"),
						},
					},
					FinishReason: lo.ToPtr("stop"),
				},
			},
		},
	}

	// Create a stream from the responses
	inputStream := streams.SliceStream(responses)

	// Transform the stream
	outputStream, err := transformer.TransformStream(context.Background(), inputStream)
	require.NoError(t, err)
	require.NotNil(t, outputStream)

	// Collect results
	var results []*httpclient.StreamEvent
	for outputStream.Next() {
		results = append(results, outputStream.Current())
	}

	require.NoError(t, outputStream.Err())

	// Verify results
	require.Len(t, results, 2)

	// Verify first chunk
	var resp1 GenerateContentResponse

	err = json.Unmarshal(results[0].Data, &resp1)
	require.NoError(t, err)
	require.Len(t, resp1.Candidates, 1)

	// Verify second chunk
	var resp2 GenerateContentResponse

	err = json.Unmarshal(results[1].Data, &resp2)
	require.NoError(t, err)
	require.Len(t, resp2.Candidates, 1)
}

func TestInboundTransformer_TransformStream_AggregatesToolCallArguments(t *testing.T) {
	transformer := NewInboundTransformer()

	responses := []*llm.Response{
		{
			ID:     "chatcmpl-tool-agg-1",
			Model:  "gemini-2.0-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						Role: "assistant",
						ToolCalls: []llm.ToolCall{
							{
								Index: 0,
								ID:    "call_1",
								Type:  "function",
								Function: llm.FunctionCall{
									Name:      "calculate",
									Arguments: `{"expression":"15 *`,
								},
							},
						},
					},
				},
			},
		},
		{
			ID:     "chatcmpl-tool-agg-1",
			Model:  "gemini-2.0-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						ToolCalls: []llm.ToolCall{
							{
								Index: 0,
								Function: llm.FunctionCall{
									Arguments: ` 23"}`,
								},
							},
						},
					},
					FinishReason: lo.ToPtr("tool_calls"),
				},
			},
		},
	}

	inputStream := streams.SliceStream(responses)
	outputStream, err := transformer.TransformStream(context.Background(), inputStream)
	require.NoError(t, err)

	var last GenerateContentResponse

	for outputStream.Next() {
		var r GenerateContentResponse
		require.NoError(t, json.Unmarshal(outputStream.Current().Data, &r))
		last = r
	}

	require.NoError(t, outputStream.Err())

	require.Len(t, last.Candidates, 1)
	require.NotNil(t, last.Candidates[0].Content)
	parts := last.Candidates[0].Content.Parts

	var fc *FunctionCall

	for _, p := range parts {
		if p != nil && p.FunctionCall != nil {
			fc = p.FunctionCall
			break
		}
	}

	require.NotNil(t, fc)
	require.Equal(t, "call_1", fc.ID)
	require.Equal(t, "calculate", fc.Name)
	require.Equal(t, "15 * 23", fc.Args["expression"])
}

func TestInboundTransformer_TransformStream_CarriesReasoningOpaqueOntoToolCall(t *testing.T) {
	transformer := NewInboundTransformer()
	opaque := "V+l5RhjeGPTC"

	responses := []*llm.Response{
		{
			ID:     "chatcmpl-opaque-1",
			Model:  "gemini-3.8-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{{
				Index: 0,
				Delta: &llm.Message{
					Role:             "assistant",
					ReasoningContent: lo.ToPtr("thinking"),
				},
			}},
		},
		{
			ID:     "chatcmpl-opaque-1",
			Model:  "gemini-3.8-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{{
				Index: 0,
				Delta: &llm.Message{
					ReasoningSignature: lo.ToPtr(opaque),
					ToolCalls: []llm.ToolCall{{
						Index: 0,
						ID:    "call_1",
						Type:  "function",
						Function: llm.FunctionCall{
							Name:      "Read",
							Arguments: `{"path":"a"}`,
						},
					}},
				},
				FinishReason: lo.ToPtr("tool_calls"),
			}},
		},
	}

	outputStream, err := transformer.TransformStream(context.Background(), streams.SliceStream(responses))
	require.NoError(t, err)

	var toolCallResp GenerateContentResponse
	for outputStream.Next() {
		var resp GenerateContentResponse
		require.NoError(t, json.Unmarshal(outputStream.Current().Data, &resp))
		for _, part := range resp.Candidates[0].Content.Parts {
			if part.FunctionCall != nil {
				toolCallResp = resp
			}
		}
	}
	require.NoError(t, outputStream.Err())

	var functionPart *Part
	for _, part := range toolCallResp.Candidates[0].Content.Parts {
		if part.FunctionCall != nil {
			functionPart = part
		}
	}
	require.NotNil(t, functionPart)
	require.Equal(t, opaque, functionPart.ThoughtSignature)
}

func TestInboundTransformer_TransformStream_FinishOnlyChunkWithReasoningSignature(t *testing.T) {
	transformer := NewInboundTransformer()

	responses := []*llm.Response{
		{
			ID:     "chatcmpl-finish-only-1",
			Model:  "gemini-2.0-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						Role: "assistant",
						Content: llm.MessageContent{
							Content: lo.ToPtr("OK"),
						},
					},
				},
			},
		},
		{
			ID:     "chatcmpl-finish-only-1",
			Model:  "gemini-2.0-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						ReasoningSignature: shared.EncodeGeminiThoughtSignature(lo.ToPtr("finish_only_signature")),
					},
					FinishReason: lo.ToPtr("stop"),
				},
			},
		},
	}

	inputStream := streams.SliceStream(responses)
	outputStream, err := transformer.TransformStream(context.Background(), inputStream)
	require.NoError(t, err)

	var results []*httpclient.StreamEvent
	for outputStream.Next() {
		results = append(results, outputStream.Current())
	}

	require.NoError(t, outputStream.Err())
	require.Len(t, results, 2)

	var firstResp GenerateContentResponse

	err = json.Unmarshal(results[0].Data, &firstResp)
	require.NoError(t, err)
	require.Len(t, firstResp.Candidates, 1)
	require.NotNil(t, firstResp.Candidates[0].Content)
	require.Len(t, firstResp.Candidates[0].Content.Parts, 1)
	require.Equal(t, "OK", firstResp.Candidates[0].Content.Parts[0].Text)

	var finishResp GenerateContentResponse

	err = json.Unmarshal(results[1].Data, &finishResp)
	require.NoError(t, err)
	require.Len(t, finishResp.Candidates, 1)
	require.Equal(t, "STOP", finishResp.Candidates[0].FinishReason)
	require.NotNil(t, finishResp.Candidates[0].Content)
	require.Len(t, finishResp.Candidates[0].Content.Parts, 1)
	require.Equal(t, "finish_only_signature", finishResp.Candidates[0].Content.Parts[0].ThoughtSignature)
	require.Contains(t, string(results[1].Data), `"text":""`)
}

func TestGeminiStreamRoundTrip_SeparateToolFinish(t *testing.T) {
	events := []*httpclient.StreamEvent{
		{Data: []byte(`{"responseId":"r1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Checking"}]}}]}`)},
	}
	paths := []string{"README.md", "omp", "."}
	for _, path := range paths {
		events = append(events, &httpclient.StreamEvent{Data: fmt.Appendf(nil,
			`{"responseId":"r1","candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"read","args":{"path":%q}}}]}}]}`, path)})
	}
	events = append(events, &httpclient.StreamEvent{Data: []byte(
		`{"responseId":"r1","candidates":[{"index":0,"finishReason":"STOP"}],"usageMetadata":{"totalTokenCount":31870}}`)})

	unified, err := (&OutboundTransformer{}).TransformStream(t.Context(), nil, streams.SliceStream(events))
	require.NoError(t, err)
	output, err := NewInboundTransformer().TransformStream(t.Context(), unified)
	require.NoError(t, err)

	var frames []GenerateContentResponse
	for output.Next() {
		var frame GenerateContentResponse
		require.NoError(t, json.Unmarshal(output.Current().Data, &frame))
		require.Len(t, frame.Candidates, 1)
		frames = append(frames, frame)
	}
	require.NoError(t, output.Err())
	require.Len(t, frames, 5)
	require.Equal(t, "Checking", frames[0].Candidates[0].Content.Parts[0].Text)
	for i, path := range paths {
		candidate := frames[i+1].Candidates[0]
		require.Empty(t, candidate.FinishReason)
		require.Len(t, candidate.Content.Parts, 1)
		call := candidate.Content.Parts[0].FunctionCall
		require.NotNil(t, call)
		require.Equal(t, "read", call.Name)
		require.Equal(t, path, call.Args["path"])
	}
	last := frames[4]
	require.Equal(t, "r1", last.ResponseID)
	require.Equal(t, "STOP", last.Candidates[0].FinishReason)
	require.Nil(t, last.Candidates[0].Content)
	require.NotNil(t, last.UsageMetadata)
	require.Equal(t, int64(31870), last.UsageMetadata.TotalTokenCount)
}

func TestInboundTransformer_TransformStream_ContentlessChoices(t *testing.T) {
	responses := []*llm.Response{
		{Choices: []llm.Choice{{Index: 0}}},
		{Choices: []llm.Choice{{Index: 0, Delta: &llm.Message{ToolCalls: []llm.ToolCall{
			{ID: "call-1", Function: llm.FunctionCall{Name: "get_time"}},
		}}}}},
		{Choices: []llm.Choice{{Index: 0}}, Usage: &llm.Usage{TotalTokens: 42}},
		{Choices: []llm.Choice{{Index: 0, FinishReason: lo.ToPtr("tool_calls")}}},
		{Choices: []llm.Choice{{Index: 1, Delta: &llm.Message{
			ReasoningSignature: shared.EncodeGeminiThoughtSignature(lo.ToPtr("pending-signature")),
		}}}},
		{Choices: []llm.Choice{{Index: 1, FinishReason: lo.ToPtr("length")}}},
	}
	output, err := NewInboundTransformer().TransformStream(t.Context(), streams.SliceStream(responses))
	require.NoError(t, err)
	next := func() GenerateContentResponse {
		t.Helper()
		require.True(t, output.Next())
		var frame GenerateContentResponse
		require.NoError(t, json.Unmarshal(output.Current().Data, &frame))
		require.Len(t, frame.Candidates, 1)
		return frame
	}
	usage := next()
	require.Nil(t, usage.Candidates[0].Content)
	require.Empty(t, usage.Candidates[0].FinishReason)
	require.NotNil(t, usage.UsageMetadata)
	require.Equal(t, int64(42), usage.UsageMetadata.TotalTokenCount)
	finish := next().Candidates[0]
	require.Equal(t, "STOP", finish.FinishReason)
	require.NotNil(t, finish.Content)
	require.Len(t, finish.Content.Parts, 1)
	call := finish.Content.Parts[0].FunctionCall
	require.NotNil(t, call)
	require.Equal(t, "get_time", call.Name)
	require.Equal(t, "call-1", call.ID)
	require.Empty(t, call.Args)
	limited := next().Candidates[0]
	require.Equal(t, int64(1), limited.Index)
	require.Equal(t, "MAX_TOKENS", limited.FinishReason)
	require.NotNil(t, limited.Content)
	require.Len(t, limited.Content.Parts, 1)
	require.Equal(t, "pending-signature", limited.Content.Parts[0].ThoughtSignature)
	require.False(t, output.Next())
	require.NoError(t, output.Err())
}

func TestGeminiStream_UnfinishedChoiceDoesNotProduceStop(t *testing.T) {
	responses := []*llm.Response{
		{Choices: []llm.Choice{{Delta: &llm.Message{Role: "assistant"}}}, Usage: &llm.Usage{TotalTokens: 1}},
		{Choices: []llm.Choice{{FinishReason: lo.ToPtr("")}}, Usage: &llm.Usage{TotalTokens: 12}},
	}
	output, err := NewInboundTransformer().TransformStream(t.Context(), streams.SliceStream(responses))
	require.NoError(t, err)
	require.True(t, output.Next())
	var frame GenerateContentResponse
	require.NoError(t, json.Unmarshal(output.Current().Data, &frame))
	require.NotNil(t, frame.UsageMetadata)
	require.Equal(t, int64(12), frame.UsageMetadata.TotalTokenCount)
	require.Len(t, frame.Candidates, 1)
	require.Empty(t, frame.Candidates[0].FinishReason)
	require.False(t, output.Next())
	require.NoError(t, output.Err())
}

func TestGeminiStream_SignatureWaitsForItsOwnCandidate(t *testing.T) {
	responses := []*llm.Response{
		{Choices: []llm.Choice{
			{Index: 0, FinishReason: lo.ToPtr("stop")},
			{Index: 1, Delta: &llm.Message{ReasoningSignature: lo.ToPtr("pending-signature")}},
		}},
		{Choices: []llm.Choice{{Index: 1, FinishReason: lo.ToPtr("stop")}}},
	}
	output, err := NewInboundTransformer().TransformStream(t.Context(), streams.SliceStream(responses))
	require.NoError(t, err)
	require.True(t, output.Next())
	require.NotContains(t, string(output.Current().Data), "pending-signature")
	require.True(t, output.Next())
	var last GenerateContentResponse
	require.NoError(t, json.Unmarshal(output.Current().Data, &last))
	require.Len(t, last.Candidates, 1)
	candidate := last.Candidates[0]
	require.Equal(t, int64(1), candidate.Index)
	require.Equal(t, "STOP", candidate.FinishReason)
	require.NotNil(t, candidate.Content)
	require.Len(t, candidate.Content.Parts, 1)
	require.Equal(t, "pending-signature", candidate.Content.Parts[0].ThoughtSignature)
	require.False(t, output.Next())
	require.NoError(t, output.Err())
}

func TestGeminiStream_TruncatedToolArgumentsFailAtFinish(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delta *llm.Message
	}{
		{name: "read"},
		{name: "read", delta: &llm.Message{Role: "assistant"}},
		{name: ""},
	} {
		responses := []*llm.Response{
			{Choices: []llm.Choice{{Delta: &llm.Message{ToolCalls: []llm.ToolCall{
				{Function: llm.FunctionCall{Name: tc.name, Arguments: `{"path":"partial`}},
			}}}}},
			{Choices: []llm.Choice{{Delta: tc.delta, FinishReason: lo.ToPtr("tool_calls")}}},
		}
		output, err := NewInboundTransformer().TransformStream(t.Context(), streams.SliceStream(responses))
		require.NoError(t, err)
		require.False(t, output.Next())
		require.ErrorContains(t, output.Err(), "invalid tool call arguments")
	}
}

func TestGeminiStream_CitationDoesNotConsumeSignature(t *testing.T) {
	events := []*httpclient.StreamEvent{
		{Data: []byte(`{"responseId":"r","candidates":[{"index":0,"content":{"parts":[{"thoughtSignature":"opaque","text":""}]}}]}`)},
		{Data: []byte(`{"responseId":"r","candidates":[{"index":0,"citationMetadata":{"citationSources":[{"uri":"https://example.org/x"}]}}]}`)},
		{Data: []byte(`{"responseId":"r","candidates":[{"index":0,"finishReason":"STOP"}]}`)},
	}
	unified, err := (&OutboundTransformer{}).TransformStream(t.Context(), nil, streams.SliceStream(events))
	require.NoError(t, err)
	output, err := NewInboundTransformer().TransformStream(t.Context(), unified)
	require.NoError(t, err)
	require.True(t, output.Next())
	require.JSONEq(t, string(events[1].Data), string(output.Current().Data))
	require.True(t, output.Next())
	require.Contains(t, string(output.Current().Data), `"thoughtSignature":"opaque"`)
	require.Contains(t, string(output.Current().Data), `"finishReason":"STOP"`)
	require.False(t, output.Next())
	require.NoError(t, output.Err())
}

func TestGeminiStreamRoundTrip_IndependentCitations(t *testing.T) {
	for _, field := range []string{"citationSources", "citations"} {
		t.Run(field, func(t *testing.T) {
			events := []*httpclient.StreamEvent{
				{Data: []byte(`{"responseId":"r","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"One. Two."}]}}]}`)},
				{Data: fmt.Appendf(nil, `{"responseId":"r","candidates":[{"index":0,"citationMetadata":{%q:[{"uri":"https://example.org/a","title":"A","endIndex":4}]}}]}`, field)},
				{Data: fmt.Appendf(nil, `{"responseId":"r","candidates":[{"index":0,"citationMetadata":{%q:[{"uri":"https://example.org/a","title":"A","startIndex":5,"endIndex":9}]},"groundingMetadata":{"webSearchQueries":["two"]},"finishReason":"STOP"}],"usageMetadata":{"totalTokenCount":14}}`, field)},
			}
			unified, err := (&OutboundTransformer{}).TransformStream(t.Context(), nil, streams.SliceStream(events))
			require.NoError(t, err)
			output, err := NewInboundTransformer().TransformStream(t.Context(), unified)
			require.NoError(t, err)
			var frames []*httpclient.StreamEvent
			for output.Next() {
				frames = append(frames, output.Current())
			}
			require.NoError(t, output.Err())
			require.Len(t, frames, 3)
			for _, i := range []int{1, 2} {
				require.JSONEq(t, string(events[i].Data), string(frames[i].Data))
			}
			body, meta, err := AggregateStreamChunks(t.Context(), frames)
			require.NoError(t, err)
			require.True(t, meta.Completed)
			require.JSONEq(t, fmt.Sprintf(`{"responseId":"r","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"One. Two."}]},"citationMetadata":{%q:[{"uri":"https://example.org/a","title":"A","endIndex":4},{"uri":"https://example.org/a","title":"A","startIndex":5,"endIndex":9}]},"groundingMetadata":{"webSearchQueries":["two"]},"finishReason":"STOP"}],"usageMetadata":{"totalTokenCount":14}}`, field), string(body))
		})
	}
}

func TestInboundTransformer_TransformStream_KeepsCitationOnlyChunks(t *testing.T) {
	transformer := NewInboundTransformer()

	grounding := &GroundingMetadata{
		WebSearchQueries: []string{"axonhub"},
		GroundingChunks: []*GroundingChunk{
			{Web: &GroundingChunkWeb{URI: "https://example.com/a", Title: "example.com"}},
		},
	}

	responses := []*llm.Response{
		{
			ID:     "chatcmpl-grounding-1",
			Model:  "gemini-2.5-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						Role:    "assistant",
						Content: llm.MessageContent{Content: lo.ToPtr("Answer")},
					},
				},
			},
		},
		// Gemini sends grounding in a candidate without content; the outbound conversion leaves Delta nil.
		convertGeminiToLLMResponse(&GenerateContentResponse{
			ResponseID:   "chatcmpl-grounding-1",
			ModelVersion: "gemini-2.5-flash",
			Candidates:   []*Candidate{{Index: 0, GroundingMetadata: grounding}},
		}, true),
		{
			ID:     "chatcmpl-grounding-1",
			Model:  "gemini-2.5-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index: 0,
					Delta: &llm.Message{
						Role: "assistant",
						Annotations: []llm.Annotation{
							{
								Type:        "url_citation",
								StartIndex:  lo.ToPtr(int64(0)),
								EndIndex:    lo.ToPtr(int64(6)),
								URLCitation: &llm.URLCitation{URL: "https://example.com/b", Title: "example.com"},
							},
						},
					},
				},
			},
		},
		{
			ID:     "chatcmpl-grounding-1",
			Model:  "gemini-2.5-flash",
			Object: "chat.completion.chunk",
			Choices: []llm.Choice{
				{
					Index:        0,
					Delta:        &llm.Message{Role: "assistant"},
					FinishReason: lo.ToPtr("stop"),
				},
			},
		},
	}

	outputStream, err := transformer.TransformStream(context.Background(), streams.SliceStream(responses))
	require.NoError(t, err)

	var results []GenerateContentResponse
	for outputStream.Next() {
		var resp GenerateContentResponse
		require.NoError(t, json.Unmarshal(outputStream.Current().Data, &resp))
		results = append(results, resp)
	}

	require.NoError(t, outputStream.Err())
	require.Len(t, results, 4)

	groundingResp := results[1]
	require.Len(t, groundingResp.Candidates, 1)
	require.NotNil(t, groundingResp.Candidates[0].GroundingMetadata)
	require.Equal(t, []string{"axonhub"}, groundingResp.Candidates[0].GroundingMetadata.WebSearchQueries)
	require.Len(t, groundingResp.Candidates[0].GroundingMetadata.GroundingChunks, 1)
	require.Equal(t, "https://example.com/a", groundingResp.Candidates[0].GroundingMetadata.GroundingChunks[0].Web.URI)

	citationResp := results[2]
	require.Len(t, citationResp.Candidates, 1)
	require.NotNil(t, citationResp.Candidates[0].CitationMetadata)
	require.Len(t, citationResp.Candidates[0].CitationMetadata.Citations, 1)
	require.Equal(t, "https://example.com/b", citationResp.Candidates[0].CitationMetadata.Citations[0].URI)

	aggregated, _, err := transformer.AggregateStreamChunks(context.Background(), lo.Map(results, func(resp GenerateContentResponse, _ int) *httpclient.StreamEvent {
		data, err := json.Marshal(resp)
		require.NoError(t, err)

		return &httpclient.StreamEvent{Data: data}
	}))
	require.NoError(t, err)
	require.Contains(t, string(aggregated), `"groundingMetadata"`)
	require.Contains(t, string(aggregated), "https://example.com/a")
}

func TestInboundTransformer_AggregateStreamChunks(t *testing.T) {
	transformer := NewInboundTransformer()

	tests := []struct {
		name           string
		chunks         []*httpclient.StreamEvent
		validateResult func(*testing.T, []byte, llm.ResponseMeta)
		expectedErr    bool
	}{
		{
			name:   "empty chunks returns empty response",
			chunks: nil,
			validateResult: func(t *testing.T, data []byte, meta llm.ResponseMeta) {
				var resp GenerateContentResponse

				err := json.Unmarshal(data, &resp)
				require.NoError(t, err)
			},
		},
		{
			name: "aggregate simple text chunks",
			chunks: []*httpclient.StreamEvent{
				{
					Data: mustMarshal(&GenerateContentResponse{
						ResponseID:   "resp-agg-1",
						ModelVersion: "gemini-2.0-flash",
						Candidates: []*Candidate{
							{
								Index: 0,
								Content: &Content{
									Role:  "model",
									Parts: []*Part{{Text: "Hello"}},
								},
							},
						},
					}),
				},
				{
					Data: mustMarshal(&GenerateContentResponse{
						ResponseID:   "resp-agg-1",
						ModelVersion: "gemini-2.0-flash",
						Candidates: []*Candidate{
							{
								Index: 0,
								Content: &Content{
									Role:  "model",
									Parts: []*Part{{Text: ", world!"}},
								},
								FinishReason: "STOP",
							},
						},
						UsageMetadata: &UsageMetadata{
							PromptTokenCount:     10,
							CandidatesTokenCount: 5,
							TotalTokenCount:      15,
						},
					}),
				},
			},
			validateResult: func(t *testing.T, data []byte, meta llm.ResponseMeta) {
				var resp GenerateContentResponse

				err := json.Unmarshal(data, &resp)
				require.NoError(t, err)
				require.Equal(t, "resp-agg-1", resp.ResponseID)
				require.Len(t, resp.Candidates, 1)

				// Find text content
				var fullText strings.Builder

				for _, part := range resp.Candidates[0].Content.Parts {
					if !part.Thought {
						fullText.WriteString(part.Text)
					}
				}

				require.Equal(t, "Hello, world!", fullText.String())

				require.NotNil(t, resp.UsageMetadata)
				require.Equal(t, int64(10), resp.UsageMetadata.PromptTokenCount)

				// Verify meta
				require.Equal(t, "resp-agg-1", meta.ID)
				require.NotNil(t, meta.Usage)
				require.Equal(t, int64(10), meta.Usage.PromptTokens)
			},
		},
		{
			name: "aggregate with thinking content",
			chunks: []*httpclient.StreamEvent{
				{
					Data: mustMarshal(&GenerateContentResponse{
						ResponseID:   "resp-think-1",
						ModelVersion: "gemini-2.0-flash-thinking",
						Candidates: []*Candidate{
							{
								Index: 0,
								Content: &Content{
									Role:  "model",
									Parts: []*Part{{Text: "Let me think...", Thought: true}},
								},
							},
						},
					}),
				},
				{
					Data: mustMarshal(&GenerateContentResponse{
						ResponseID:   "resp-think-1",
						ModelVersion: "gemini-2.0-flash-thinking",
						Candidates: []*Candidate{
							{
								Index: 0,
								Content: &Content{
									Role:  "model",
									Parts: []*Part{{Text: "The answer is 42."}},
								},
								FinishReason: "STOP",
							},
						},
					}),
				},
			},
			validateResult: func(t *testing.T, data []byte, meta llm.ResponseMeta) {
				var resp GenerateContentResponse

				err := json.Unmarshal(data, &resp)
				require.NoError(t, err)
				require.Len(t, resp.Candidates, 1)

				// Find thinking and text parts
				var hasThinking, hasText bool

				for _, part := range resp.Candidates[0].Content.Parts {
					if part.Thought && part.Text == "Let me think..." {
						hasThinking = true
					}

					if !part.Thought && part.Text == "The answer is 42." {
						hasText = true
					}
				}

				require.True(t, hasThinking, "should have thinking part")
				require.True(t, hasText, "should have text part")
			},
		},
		{
			name: "aggregate with tool calls",
			chunks: []*httpclient.StreamEvent{
				{
					Data: mustMarshal(&GenerateContentResponse{
						ResponseID:   "resp-tool-1",
						ModelVersion: "gemini-2.0-flash",
						Candidates: []*Candidate{
							{
								Index: 0,
								Content: &Content{
									Role: "model",
									Parts: []*Part{
										{
											FunctionCall: &FunctionCall{
												ID:   "call-1",
												Name: "get_weather",
												Args: map[string]any{"location": "Tokyo"},
											},
										},
									},
								},
								FinishReason: "STOP",
							},
						},
					}),
				},
			},
			validateResult: func(t *testing.T, data []byte, meta llm.ResponseMeta) {
				var resp GenerateContentResponse

				err := json.Unmarshal(data, &resp)
				require.NoError(t, err)
				require.Len(t, resp.Candidates, 1)

				// Find function call part
				var hasFunctionCall bool

				for _, part := range resp.Candidates[0].Content.Parts {
					if part.FunctionCall != nil {
						hasFunctionCall = true

						require.Equal(t, "call-1", part.FunctionCall.ID)
						require.Equal(t, "get_weather", part.FunctionCall.Name)
					}
				}

				require.True(t, hasFunctionCall, "should have function call part")
			},
		},
		{
			name: "skip empty chunks",
			chunks: []*httpclient.StreamEvent{
				{
					Data: []byte{},
				},
				{
					Data: mustMarshal(&GenerateContentResponse{
						ResponseID:   "resp-skip-1",
						ModelVersion: "gemini-2.0-flash",
						Candidates: []*Candidate{
							{
								Index: 0,
								Content: &Content{
									Role:  "model",
									Parts: []*Part{{Text: "Valid response"}},
								},
								FinishReason: "STOP",
							},
						},
					}),
				},
			},
			validateResult: func(t *testing.T, data []byte, meta llm.ResponseMeta) {
				var resp GenerateContentResponse

				err := json.Unmarshal(data, &resp)
				require.NoError(t, err)
				require.Len(t, resp.Candidates, 1)

				var fullText strings.Builder

				for _, part := range resp.Candidates[0].Content.Parts {
					if !part.Thought {
						fullText.WriteString(part.Text)
					}
				}

				require.Equal(t, "Valid response", fullText.String())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, meta, err := transformer.AggregateStreamChunks(context.Background(), tt.chunks)

			if tt.expectedErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)

			if tt.validateResult != nil {
				tt.validateResult(t, data, meta)
			}
		})
	}
}

func TestInboundTransformer_StreamTransformation_WithTestData(t *testing.T) {
	transformer := NewInboundTransformer()

	tests := []struct {
		name               string
		inputStreamFile    string
		expectedStreamFile string
		expectedAggregated func(t *testing.T, result *GenerateContentResponse)
	}{
		{
			name:               "stream transformation with stop finish reason",
			inputStreamFile:    "llm-stop.stream.jsonl",
			expectedStreamFile: "gemini-stop.stream.jsonl",
			expectedAggregated: func(t *testing.T, result *GenerateContentResponse) {
				t.Helper()
				require.Equal(t, "resp-gemini-stop-1", result.ResponseID)
				require.Equal(t, "gemini-2.0-flash", result.ModelVersion)
				require.Len(t, result.Candidates, 1)
				require.NotNil(t, result.Candidates[0].Content)

				// Verify the complete content
				var fullText strings.Builder

				for _, part := range result.Candidates[0].Content.Parts {
					if !part.Thought {
						fullText.WriteString(part.Text)
					}
				}

				require.Equal(t, "Hello, world!", fullText.String())
				require.Equal(t, "STOP", result.Candidates[0].FinishReason)
			},
		},
		{
			name:               "stream transformation with tool calls",
			inputStreamFile:    "llm-tool.stream.jsonl",
			expectedStreamFile: "gemini-tool.stream.jsonl",
			expectedAggregated: func(t *testing.T, result *GenerateContentResponse) {
				t.Helper()
				require.Equal(t, "resp-gemini-tool-1", result.ResponseID)
				require.Len(t, result.Candidates, 1)

				// Find function call parts (aggregator may not preserve text when tool calls present)
				var hasFunctionCall bool

				for _, part := range result.Candidates[0].Content.Parts {
					if part.FunctionCall != nil {
						hasFunctionCall = true

						require.Equal(t, "get_weather", part.FunctionCall.Name)
						require.Equal(t, "Tokyo", part.FunctionCall.Args["location"])
					}
				}

				require.True(t, hasFunctionCall, "should have function call part")
			},
		},
		{
			name:               "stream transformation with text and aggregated tool call deltas",
			inputStreamFile:    "llm-tool2.stream.jsonl",
			expectedStreamFile: "gemini-tool2.stream.jsonl",
			expectedAggregated: func(t *testing.T, result *GenerateContentResponse) {
				t.Helper()
				require.Equal(t, "chatcmpl-C2W6446YQfJg7YrSTSPbxFlnlM14H", result.ResponseID)
				require.Equal(t, "gpt-4o-2024-11-20", result.ModelVersion)
				require.Len(t, result.Candidates, 1)
				require.NotNil(t, result.Candidates[0].Content)

				var (
					fullText        strings.Builder
					hasFunctionCall bool
				)

				for _, part := range result.Candidates[0].Content.Parts {
					if part == nil {
						continue
					}

					if part.FunctionCall != nil {
						hasFunctionCall = true

						require.Equal(t, "get_user_city", part.FunctionCall.Name)
						require.Equal(t, "123", part.FunctionCall.Args["user_id"])

						continue
					}

					if !part.Thought {
						fullText.WriteString(part.Text)
					}
				}

				require.Equal(t, "Let me check that for you.", fullText.String())
				require.True(t, hasFunctionCall, "should have function call part")
			},
		},
		{
			name:               "stream transformation with text and parallel aggregated tool call deltas",
			inputStreamFile:    "llm-tool-parallel.stream.jsonl",
			expectedStreamFile: "gemini-tool-parallel.stream.jsonl",
			expectedAggregated: func(t *testing.T, result *GenerateContentResponse) {
				t.Helper()
				require.Equal(t, "msg_bdrk_01UJYyE5HVJvdHL9cSvFeFg2", result.ResponseID)
				require.Equal(t, "claude-sonnet-4-20250514", result.ModelVersion)
				require.Len(t, result.Candidates, 1)
				require.NotNil(t, result.Candidates[0].Content)

				var (
					fullText     strings.Builder
					toolCalls    []*FunctionCall
					finishReason string
				)

				for _, part := range result.Candidates[0].Content.Parts {
					if part == nil {
						continue
					}

					if part.FunctionCall != nil {
						toolCalls = append(toolCalls, part.FunctionCall)
						continue
					}

					if !part.Thought {
						fullText.WriteString(part.Text)
					}
				}

				finishReason = result.Candidates[0].FinishReason

				require.Equal(t, "I'll help you get the weather information for San Francisco, CA. Let me start by getting the coordinates for San Francisco and determining the appropriate temperature unit for the US.", fullText.String())
				require.Equal(t, "STOP", finishReason)
				require.Len(t, toolCalls, 2)
				require.Equal(t, "get_coordinates", toolCalls[0].Name)
				require.Equal(t, "San Francisco, CA", toolCalls[0].Args["location"])
				require.Equal(t, "get_temperature_unit", toolCalls[1].Name)
				require.Equal(t, "United States", toolCalls[1].Args["country"])
			},
		},
		{
			name:               "stream transformation with thinking content",
			inputStreamFile:    "llm-think.stream.jsonl",
			expectedStreamFile: "gemini-think.stream.jsonl",
			expectedAggregated: func(t *testing.T, result *GenerateContentResponse) {
				t.Helper()
				require.Equal(t, "resp-gemini-think-1", result.ResponseID)
				require.Len(t, result.Candidates, 1)

				// Find thinking and text parts
				var hasThinking, hasText bool

				for _, part := range result.Candidates[0].Content.Parts {
					if part.Thought {
						hasThinking = true

						require.Contains(t, part.Text, "think")
					}

					if !part.Thought && part.Text != "" {
						hasText = true

						require.Equal(t, "The answer is 42.", part.Text)
					}
				}

				require.True(t, hasThinking, "should have thinking part")
				require.True(t, hasText, "should have text part")
			},
		},
		{
			name:               "stream transformation with parallel tool calls",
			inputStreamFile:    "llm-parallel_tool.stream.jsonl",
			expectedStreamFile: "gemini-parallel_tool.stream.jsonl",
			expectedAggregated: func(t *testing.T, result *GenerateContentResponse) {
				t.Helper()
				require.Equal(t, "resp-gemini-parallel-1", result.ResponseID)
				require.Len(t, result.Candidates, 1)

				// Count function calls
				var functionCallCount int

				for _, part := range result.Candidates[0].Content.Parts {
					if part.FunctionCall != nil {
						functionCallCount++
					}
				}

				require.Equal(t, 2, functionCallCount, "should have 2 function calls")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Load LLM format responses
			llmResponses, err := xtest.LoadLlmResponses(t, tt.inputStreamFile)
			require.NoError(t, err)

			// Load expected events from the expected stream file
			expectedEvents, err := xtest.LoadStreamChunks(t, tt.expectedStreamFile)
			require.NoError(t, err)

			// Create a mock stream from LLM responses
			mockStream := streams.SliceStream(llmResponses)

			// Transform the stream (LLM -> Gemini)
			transformedStream, err := transformer.TransformStream(t.Context(), mockStream)
			require.NoError(t, err)

			// Collect all transformed events
			var actualEvents []*httpclient.StreamEvent

			for transformedStream.Next() {
				event := transformedStream.Current()
				if event != nil && len(event.Data) > 0 {
					actualEvents = append(actualEvents, event)
				}
			}

			require.NoError(t, transformedStream.Err())

			// Compare transformed events against golden file (semantic JSON equality).
			require.Equal(t, len(expectedEvents), len(actualEvents), "event count should match expected")

			for i := range expectedEvents {
				var expected, actual GenerateContentResponse

				err := json.Unmarshal(expectedEvents[i].Data, &expected)
				require.NoError(t, err, "unmarshal expected event %d", i)

				err = json.Unmarshal(actualEvents[i].Data, &actual)
				require.NoError(t, err, "unmarshal actual event %d", i)

				require.Equal(t, expected, actual, fmt.Sprintf("event %d mismatch", i))
			}

			// Test aggregation
			aggregatedBytes, meta, err := transformer.AggregateStreamChunks(t.Context(), actualEvents)
			require.NoError(t, err)
			require.NotEmpty(t, meta.ID)

			var aggregatedResp GenerateContentResponse

			err = json.Unmarshal(aggregatedBytes, &aggregatedResp)
			require.NoError(t, err)

			// Run custom validation if provided
			if tt.expectedAggregated != nil {
				tt.expectedAggregated(t, &aggregatedResp)
			}
		})
	}
}

func TestInboundTransformer_TransformStreamChunk_FinishReasons(t *testing.T) {
	transformer := NewInboundTransformer()

	tests := []struct {
		name                 string
		llmFinishReason      string
		expectedGeminiReason string
	}{
		{"stop to STOP", "stop", "STOP"},
		{"length to MAX_TOKENS", "length", "MAX_TOKENS"},
		{"content_filter to SAFETY", "content_filter", "SAFETY"},
		{"tool_calls to STOP", "tool_calls", "STOP"},
		{"unknown to STOP", "unknown", "STOP"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := &llm.Response{
				ID:     "test-123",
				Model:  "gemini-2.0-flash",
				Object: "chat.completion.chunk",
				Choices: []llm.Choice{
					{
						Index: 0,
						Delta: &llm.Message{
							Role: "assistant",
							Content: llm.MessageContent{
								Content: lo.ToPtr("test"),
							},
						},
						FinishReason: lo.ToPtr(tt.llmFinishReason),
					},
				},
			}

			event, err := transformer.TransformStreamChunk(context.Background(), response)
			require.NoError(t, err)
			require.NotNil(t, event)

			var geminiResp GenerateContentResponse

			err = json.Unmarshal(event.Data, &geminiResp)
			require.NoError(t, err)
			require.Len(t, geminiResp.Candidates, 1)
			require.Equal(t, tt.expectedGeminiReason, geminiResp.Candidates[0].FinishReason)
		})
	}
}
