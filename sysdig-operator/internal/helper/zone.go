package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var zoneClient = &http.Client{Timeout: 15 * time.Second}

func findZone(ctx context.Context, apiEndpoint, token, name string) (int64, error) {
	zonesURL := strings.TrimRight(apiEndpoint, "/") + "/platform/v2/zones"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, zonesURL+"?filter="+url.QueryEscape("name:"+name), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := zoneClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return 0, fmt.Errorf("list zones: status %d: %s", resp.StatusCode, body)
	}
	var result struct {
		Data []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, fmt.Errorf("decode zones: %w", err)
	}
	for _, zone := range result.Data {
		if strings.EqualFold(zone.Name, name) {
			if zone.ID == 0 {
				return 0, fmt.Errorf("zone %q has no ID", name)
			}
			return zone.ID, nil
		}
	}
	return 0, nil
}

// EnsureZone returns the project zone, creating it when it does not exist.
func EnsureZone(ctx context.Context, apiEndpoint, token, projectID string) (int64, error) {
	name := projectID + "-team-secure-zone"
	zonesURL := strings.TrimRight(apiEndpoint, "/") + "/platform/v2/zones"

	id, err := findZone(ctx, apiEndpoint, token, name)
	if id != 0 || err != nil {
		return id, err
	}

	payload, err := json.Marshal(map[string]any{
		"name": name,
		"scopes": []any{map[string]any{"filters": []any{map[string]any{
			"resourceType": "kubernetes",
			"expressions": []any{map[string]any{
				"field": "namespace", "operator": "contains", "value": []string{projectID},
			}},
		}}}},
	})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, zonesURL, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := zoneClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		// Another reconciliation may have created the same zone after our lookup.
		id, err := findZone(ctx, apiEndpoint, token, name)
		if id != 0 || err != nil {
			return id, err
		}
		return 0, fmt.Errorf("zone %q conflicted but was not found", name)
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return 0, fmt.Errorf("create zone %q: status %d: %s", name, resp.StatusCode, body)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return 0, fmt.Errorf("decode created zone: %w", err)
	}
	if created.ID == 0 {
		return 0, fmt.Errorf("created zone %q has no ID", name)
	}
	return created.ID, nil
}

// DeleteZone removes the exact project zone after its Secure team is deleted.
func DeleteZone(ctx context.Context, apiEndpoint, token, projectID string) error {
	if projectID == "" {
		return fmt.Errorf("delete zone: empty project ID")
	}
	name := projectID + "-team-secure-zone"
	id, err := findZone(ctx, apiEndpoint, token, name)
	if err != nil {
		return fmt.Errorf("find zone %q: %w", name, err)
	}
	if id == 0 {
		return nil
	}
	zoneURL := fmt.Sprintf("%s/platform/v2/zones/%d", strings.TrimRight(apiEndpoint, "/"), id)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, zoneURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := zoneClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("delete zone %q (ID %d): status %d: %s", name, id, resp.StatusCode, body)
}
