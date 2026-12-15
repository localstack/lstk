package azureconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/localstack/lstk/internal/output"
)

// metadataPath is what `az cloud register/update` requests to discover endpoints.
const metadataPath = "/metadata/endpoints?api-version=2022-09-01"

// checkMetadataEndpoint verifies that the emulator can serve the request `az` makes
// while registering the cloud. The health endpoint doesn't tell: it answers 200 even
// when the license doesn't include Azure. `az` itself reports only the status code,
// so the reason in the response body has to be shown from here.
func checkMetadataEndpoint(ctx context.Context, sink output.Sink, endpointURL string) error {
	ctx, span := otel.Tracer("github.com/localstack/lstk/internal/azureconfig").Start(ctx, "azureconfig.checkMetadataEndpoint")
	defer span.End()

	url := strings.TrimRight(endpointURL, "/") + metadataPath
	span.SetAttributes(attribute.String("azure.metadata_url", url))

	resp, err := httpGet(ctx, url)
	if err != nil {
		return fmt.Errorf("could not get the cloud metadata from the LocalStack Azure emulator: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		return nil
	}

	message := azureErrorMessage(resp.Body)
	sink.Emit(metadataErrorEvent(resp.StatusCode, message))
	return output.NewSilentError(fmt.Errorf("azure cloud metadata request failed with status %d: %s", resp.StatusCode, message))
}

// azureErrorMessage returns error.message from an ARM error response, or "" if there is none.
func azureErrorMessage(body io.Reader) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 64*1024)).Decode(&parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Error.Message)
}

func metadataErrorEvent(status int, message string) output.ErrorEvent {
	// Only the message identifies a license problem: the emulator answers with the
	// same status and error code for an operation it doesn't implement.
	if strings.Contains(strings.ToLower(message), "license") {
		return output.ErrorEvent{
			Title:   message,
			Actions: []output.ErrorAction{{Label: "Check your licenses:", Value: "https://app.localstack.cloud"}},
			Code:    output.ErrLicenseNotCovered,
		}
	}

	summary := fmt.Sprintf("%s (HTTP %d)", message, status)
	if message == "" {
		summary = fmt.Sprintf("/metadata/endpoints returned HTTP %d", status)
	}
	return output.ErrorEvent{
		Title:   "The LocalStack Azure emulator can't serve the Azure CLI",
		Summary: summary,
		Actions: []output.ErrorAction{{Label: "View the logs:", Value: "lstk logs"}},
	}
}
