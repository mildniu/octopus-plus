package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	dbmodel "github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/transformer/model"
	"github.com/bestruirui/octopus/internal/transformer/outbound"
	"github.com/bestruirui/octopus/internal/utils/log"
)

// Only an actual upstream rejection BEFORE output can trigger a protocol
// retry. Do not infer a rejected request from a timeout or a stream event.
type rejectedEndpoint struct {
	status int
	body   string
}

func (e *rejectedEndpoint) Error() string {
	return fmt.Sprintf("upstream error: %d: %s", e.status, e.body)
}

type protocolError struct {
	Code    string
	Param   string
	Message string
}

func (e *rejectedEndpoint) detail() protocolError {
	var envelope struct{ Error protocolError }
	if json.Unmarshal([]byte(e.body), &envelope) == nil && (envelope.Error.Message != "" || envelope.Error.Code != "") {
		return envelope.Error
	}
	return protocolError{Message: e.body}
}

func rejectedProtocol(status int, d protocolError) bool {
	switch status {
	case 400, 404, 405, 415, 422:
	default:
		return false
	}
	text := strings.ToLower(strings.TrimSpace(d.Message))
	switch d.Code {
	case "unsupported_endpoint", "endpoint_not_found", "unknown_endpoint", "unsupported_api_format", "unsupported_protocol":
		return true
	case "", "invalid_request_error", "not_found", "bad_request":
	default:
		return false
	}
	if status == 404 && text == "404 page not found" {
		return true
	}
	for _, s := range []string{"unsupported endpoint", "endpoint not supported", "unknown endpoint", "endpoint not found", "unsupported api format", "unsupported protocol", "only supported in the responses api", "only supports /v1/", "use /v1/responses instead", "use /v1/chat/completions instead", "use /v1/messages instead", "not supported in the v1/chat/completions endpoint", "not supported in the v1/responses endpoint"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// Prefer an explicit hint or a supported alternative from the model's own
// metadata. With no usable metadata, try the client's wire format or the
// other OpenAI endpoint. Never guess a different host, key, or model.
func otherProtocol(from outbound.OutboundType, format model.APIFormat, raw, message string) (outbound.OutboundType, bool) {
	if !outbound.IsChatChannelType(from) {
		return from, false
	}
	incoming, ok := map[model.APIFormat]outbound.OutboundType{
		model.APIFormatOpenAIChatCompletion: outbound.OutboundTypeOpenAIChat,
		model.APIFormatOpenAIResponse:       outbound.OutboundTypeOpenAIResponse,
		model.APIFormatAnthropicMessage:     outbound.OutboundTypeAnthropic,
	}[format]
	if !ok {
		return from, false
	}
	var choices []outbound.OutboundType
	text := strings.ToLower(message)
	for _, hint := range []struct {
		token string
		route outbound.OutboundType
	}{
		{"/responses", outbound.OutboundTypeOpenAIResponse}, {"responses api", outbound.OutboundTypeOpenAIResponse},
		{"/chat/completions", outbound.OutboundTypeOpenAIChat}, {"/messages", outbound.OutboundTypeAnthropic},
		{":generatecontent", outbound.OutboundTypeGemini},
	} {
		if strings.Contains(text, hint.token) {
			choices = append(choices, hint.route)
		}
	}
	if meta, ok := dbmodel.ParseSiteModelRouteMetadata(raw); ok {
		for _, rt := range meta.NormalizedEndpointTypes {
			route := dbmodel.SiteModelRouteType(rt)
			if dbmodel.IsProjectedSiteModelRouteType(route) && route.ToOutboundType() == incoming {
				choices = append(choices, incoming)
			}
		}
		for _, rt := range meta.NormalizedEndpointTypes {
			route := dbmodel.SiteModelRouteType(rt)
			if dbmodel.IsProjectedSiteModelRouteType(route) {
				choices = append(choices, route.ToOutboundType())
			}
		}
	}
	choices = append(choices, incoming)
	if from == outbound.OutboundTypeOpenAIChat {
		choices = append(choices, outbound.OutboundTypeOpenAIResponse)
	} else {
		choices = append(choices, outbound.OutboundTypeOpenAIChat)
	}
	for _, to := range choices {
		if to == from || !outbound.IsChatChannelType(to) {
			continue
		}
		if (from == outbound.OutboundTypeVolcengine && to == outbound.OutboundTypeOpenAIResponse) || (from == outbound.OutboundTypeOpenAIResponse && to == outbound.OutboundTypeVolcengine) {
			continue
		}
		return to, true
	}
	return from, false
}

var rejectedReference = regexp.MustCompile(`^input\[([0-9]+)\]\.item_reference$`)

// Only remove a converter-generated field when the server explicitly
// rejects it. The function result still references its call via call_id.
func removeGeneratedReferences(req *http.Request, idx int) ([]byte, bool) {
	raw, err := readOutboundRequestBody(req)
	if err != nil {
		return nil, false
	}
	var obj map[string]json.RawMessage
	var input []map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || json.Unmarshal(obj["input"], &input) != nil || idx < 0 || idx >= len(input) {
		return nil, false
	}
	fixed := false
	for i, item := range input {
		var callID, ref string
		if string(item["type"]) != `"function_call_output"` || json.Unmarshal(item["call_id"], &callID) != nil || callID == "" || json.Unmarshal(item["item_reference"], &ref) != nil || ref == "" {
			continue
		}
		delete(item, "item_reference")
		if i == idx {
			fixed = true
		}
	}
	if !fixed {
		return nil, false
	}
	obj["input"], err = json.Marshal(input)
	if err != nil {
		return nil, false
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return nil, false
	}
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.Body, _ = req.GetBody()
	req.ContentLength = int64(len(body))
	return body, true
}

func (ra *relayAttempt) forwardViaHTTP(ctx context.Context) (int, error) {
	status, err := ra.forwardHTTPOnce(ctx)
	upstream, ok := err.(*rejectedEndpoint)
	if !ok || ctx.Err() != nil || status != upstream.status || ra.inferredNative || ra.streamPayloadWritten.Load() || ra.compatRetry || len(upstream.body) > 32768 {
		return status, err
	}
	r := ra.internalRequest
	if r == nil || r.HasOpenAIResponsesPassthrough() || r.OpenAIPreviousResponseID() != "" || len(r.Conversation) > 0 || r.IsImageGenerationRequest() || r.IsEmbeddingRequest() {
		return status, err
	}
	d := upstream.detail()
	current := ra.channel.Type
	if status == 400 && d.Code == "unknown_parameter" && current == outbound.OutboundTypeOpenAIResponse && r.RawAPIFormat != model.APIFormatOpenAIResponse {
		fields := rejectedReference.FindStringSubmatch(d.Param)
		if len(fields) == 0 {
			return status, err
		}
		index, e := strconv.Atoi(fields[1])
		if e != nil {
			return status, err
		}
		ra.omitReferenceAt = &index
	} else {
		if !rejectedProtocol(status, d) {
			return status, err
		}
		raw, ok := automaticRoute(ctx, ra.channel, r.Model)
		if !ok {
			return status, err
		}
		next, ok := otherProtocol(current, r.RawAPIFormat, raw, d.Message)
		if !ok {
			return status, err
		}
		candidate := *ra.channel
		candidate.Type = next
		ra.channel = &candidate
	}
	ra.compatRetry = true
	ra.outAdapter = outbound.Get(ra.channel.Type)
	ra.retryAfter = 0
	ra.firstTokenBudget = nil
	log.Infof("protocol compatibility retry channel=%d from=%d to=%d generated_reference=%t", ra.channel.ID, current, ra.channel.Type, ra.omitReferenceAt != nil)
	return ra.forwardHTTPOnce(ctx)
}
