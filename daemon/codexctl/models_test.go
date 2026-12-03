package codexctl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// pagedModelList answers model/list with one page per cursor.
func pagedModelList(pages map[string]string) func(context.Context, string, any) (json.RawMessage, error) {
	return func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "model/list" {
			return nil, errors.New("unexpected " + method)
		}
		cursor, _ := params.(map[string]any)["cursor"].(string)
		return json.RawMessage(pages[cursor]), nil
	}
}

func TestListModelsFollowsPagesAndDropsHiddenModels(t *testing.T) {
	models, err := listModels(context.Background(), pagedModelList(map[string]string{
		"":      `{"data":[{"id":"a","model":"gpt-a","displayName":"GPT-A","hidden":false,"defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low","description":"x"},{"reasoningEffort":"high","description":"y"}],"inputModalities":["text","image"]},{"id":"h","model":"gpt-hidden","hidden":true}],"nextCursor":"page2"}`,
		"page2": `{"data":[{"id":"b","model":"","displayName":"B","hidden":false,"supportedReasoningEfforts":[],"inputModalities":["text"]}],"nextCursor":null}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	a := models[0]
	if a.ID != "gpt-a" || a.DisplayName != "GPT-A" || a.DefaultEffort != "low" || strings.Join(a.Efforts, ",") != "low,high" || strings.Join(a.Modalities, ",") != "text,image" {
		t.Fatalf("a = %+v", a)
	}
	if models[1].ID != "b" || len(models[1].Efforts) != 0 {
		t.Fatalf("second page = %+v", models[1])
	}
}

func TestListModelsSurfacesCodexRefusal(t *testing.T) {
	refuse := func(context.Context, string, any) (json.RawMessage, error) {
		return nil, errors.New("method not found")
	}
	if _, err := listModels(context.Background(), refuse); err == nil || !strings.Contains(err.Error(), "method not found") {
		t.Fatalf("err = %v", err)
	}
}
