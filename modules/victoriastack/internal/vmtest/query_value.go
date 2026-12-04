package vmtest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// QueryValue runs an instant query and returns the value of the first
// resulting sample, or an empty string if there is no result.
func QueryValue(ctx context.Context, queryURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL, http.NoBody)
	if err != nil {
		return "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, body)
	}

	var response struct {
		Data struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return "", err
	}

	if len(response.Data.Result) == 0 || len(response.Data.Result[0].Value) != 2 {
		return "", nil
	}

	return fmt.Sprint(response.Data.Result[0].Value[1]), nil
}
