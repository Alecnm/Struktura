package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTagKindValidate(t *testing.T) {
	tests := []struct {
		name    string
		kind    TagKind
		wantErr bool
	}{
		{name: "def is valid", kind: KindDef, wantErr: false},
		{name: "ref is valid", kind: KindRef, wantErr: false},
		{name: "unknown is invalid", kind: TagKind("call"), wantErr: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			err := tt.kind.Validate()
			if tt.wantErr && err == nil {
				t.Fatalf("expected error for kind %q", tt.kind)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error for kind %q: %v", tt.kind, err)
			}
		})
	}
}

func TestParseTagKind(t *testing.T) {
	kind, err := ParseTagKind("def")
	if err != nil {
		t.Fatalf("ParseTagKind returned unexpected error: %v", err)
	}
	if kind != KindDef {
		t.Fatalf("ParseTagKind got %q, want %q", kind, KindDef)
	}

	if _, err := ParseTagKind("bad"); err == nil {
		t.Fatalf("ParseTagKind expected error for invalid kind")
	}
}

func TestUnknownKindValidationDoesNotPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Validate panicked: %v", r)
		}
	}()

	_ = TagKind("unknown").Validate()
}

func TestMapResultJSONContract(t *testing.T) {
	result := MapResult{
		Files: []FileReport{
			{
				Path:     "pkg/model/models.go",
				DefCount: 2,
				RefCount: 1,
				Errors:   []string{"parse warning"},
			},
		},
		RankedTags: []RankedTag{
			{
				File: "pkg/model/models.go",
				Rank: 0.75,
				Tag: Tag{
					Kind:   KindDef,
					Symbol: "MapResult",
					Line:   42,
				},
			},
		},
		Warnings: []string{"partial parse"},
	}

	got, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("json.Marshal returned unexpected error: %v", err)
	}

	const want = `{"files":[{"path":"pkg/model/models.go","def_count":2,"ref_count":1,"errors":["parse warning"]}],"ranked_tags":[{"file":"pkg/model/models.go","rank":0.75,"tag":{"kind":"def","symbol":"MapResult","line":42}}],"warnings":["partial parse"]}`
	if string(got) != want {
		t.Fatalf("MapResult JSON contract mismatch\n got: %s\nwant: %s", string(got), want)
	}
}

func TestSearchAndOutlineJSONContracts(t *testing.T) {
	search := SearchSymbolsResponse{
		Query: "Target",
		Mode:  SearchModeVector,
		Items: []SearchItem{
			{Kind: SearchMatchSymbol, File: "core/target.go", Line: 3, EndLine: 5, Symbol: "Target", TagKind: KindDef, Score: 0.75},
			{Kind: SearchMatchFile, File: "core/target.go"},
		},
		Truncated:  true,
		TokenCount: 12,
		Warnings:   []string{"partial"},
	}
	raw, err := json.Marshal(search)
	if err != nil {
		t.Fatalf("marshal search response: %v", err)
	}
	var decoded SearchSymbolsResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal search response: %v", err)
	}
	if len(decoded.Items) != 2 || decoded.Items[0].Kind != SearchMatchSymbol ||
		decoded.Items[0].TagKind != KindDef || decoded.Items[0].EndLine != 5 ||
		decoded.Items[0].Score != 0.75 || decoded.Mode != SearchModeVector ||
		decoded.Items[1].Kind != SearchMatchFile || !decoded.Truncated ||
		decoded.TokenCount != 12 {
		t.Fatalf("search response round-trip mismatch: %s", raw)
	}
	req := SearchSymbolsRequest{Root: ".", Query: "q", TokenBudget: 10, Mode: SearchModeVector}
	rawReq, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal search request: %v", err)
	}
	if !strings.Contains(string(rawReq), `"mode":"vector"`) {
		t.Fatalf("search request JSON missing mode: %s", rawReq)
	}

	outline := FileOutlineResponse{
		File: "core/target.go",
		Items: []OutlineItem{
			{Kind: KindDef, Symbol: "Disk", Line: 7, EndLine: 7, Receiver: "Disk", Interface: true},
		},
		TokenCount: 4,
	}
	raw, err = json.Marshal(outline)
	if err != nil {
		t.Fatalf("marshal outline response: %v", err)
	}
	var decodedOutline FileOutlineResponse
	if err := json.Unmarshal(raw, &decodedOutline); err != nil {
		t.Fatalf("unmarshal outline response: %v", err)
	}
	if len(decodedOutline.Items) != 1 || decodedOutline.Items[0].Receiver != "Disk" ||
		!decodedOutline.Items[0].Interface || decodedOutline.Items[0].EndLine != 7 {
		t.Fatalf("outline response round-trip mismatch: %s", raw)
	}
}

func TestChangedFileHintJSONContracts(t *testing.T) {
	mapResult := MapResult{ChangedFiles: []string{"a.go", "b.go"}}
	raw, err := json.Marshal(mapResult)
	if err != nil {
		t.Fatalf("marshal map result: %v", err)
	}
	if !strings.Contains(string(raw), `"changed_files":["a.go","b.go"]`) {
		t.Fatalf("map result JSON missing changed_files: %s", raw)
	}
	empty, err := json.Marshal(MapResult{})
	if err != nil {
		t.Fatalf("marshal empty map result: %v", err)
	}
	if strings.Contains(string(empty), "changed_files") {
		t.Fatalf("empty map result should omit changed_files: %s", empty)
	}

	req := NeighborhoodRequest{
		Target:       "Target",
		Hops:         1,
		TokenBudget:  100,
		ChatFiles:    []string{"chat.go"},
		ChangedFiles: []string{"changed.go"},
		GitChanged:   true,
	}
	raw, err = json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal neighborhood request: %v", err)
	}
	for _, want := range []string{`"chat_files":["chat.go"]`, `"changed_files":["changed.go"]`, `"git_changed":true`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("neighborhood request JSON missing %s: %s", want, raw)
		}
	}
	resp := NeighborhoodResponse{Target: "Target", Items: []NeighborhoodItem{}, ChangedFiles: []string{"changed.go"}}
	raw, err = json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal neighborhood response: %v", err)
	}
	if !strings.Contains(string(raw), `"changed_files":["changed.go"]`) {
		t.Fatalf("neighborhood response JSON missing changed_files: %s", raw)
	}
}

func TestTagQualifierAndImportJSONContracts(t *testing.T) {
	qualified := Tag{Kind: KindRef, Symbol: "Target", Line: 4, Qualifier: "core"}
	raw, err := json.Marshal(qualified)
	if err != nil {
		t.Fatalf("marshal qualified tag: %v", err)
	}
	const wantQualified = `{"kind":"ref","symbol":"Target","line":4,"qualifier":"core"}`
	if string(raw) != wantQualified {
		t.Fatalf("qualified tag JSON mismatch\n got: %s\nwant: %s", raw, wantQualified)
	}

	plain := Tag{Kind: KindDef, Symbol: "Target", Line: 3}
	raw, err = json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal plain tag: %v", err)
	}
	if string(raw) != `{"kind":"def","symbol":"Target","line":3}` {
		t.Fatalf("plain tag JSON unexpectedly includes qualifier: %s", raw)
	}

	imp := Import{Alias: "core", Path: "example.com/project/core"}
	raw, err = json.Marshal(imp)
	if err != nil {
		t.Fatalf("marshal import: %v", err)
	}
	if string(raw) != `{"alias":"core","path":"example.com/project/core"}` {
		t.Fatalf("import JSON mismatch: %s", raw)
	}

	method := Tag{Kind: KindDef, Symbol: "Save", Line: 2, Receiver: "Storer", Interface: true}
	raw, err = json.Marshal(method)
	if err != nil {
		t.Fatalf("marshal method tag: %v", err)
	}
	if string(raw) != `{"kind":"def","symbol":"Save","line":2,"receiver":"Storer","interface":true}` {
		t.Fatalf("method tag JSON mismatch: %s", raw)
	}

	binding := TypeBinding{Name: "store", Type: "Storer"}
	raw, err = json.Marshal(binding)
	if err != nil {
		t.Fatalf("marshal type binding: %v", err)
	}
	if string(raw) != `{"name":"store","type":"Storer"}` {
		t.Fatalf("type binding JSON mismatch: %s", raw)
	}
}

func TestQueryModelJSONContracts(t *testing.T) {
	neighborhood := NeighborhoodResponse{
		Target:      "Target",
		TargetFiles: []string{"target.go"},
		Items: []NeighborhoodItem{
			{
				Direction: NeighborCaller,
				File:      "caller.go",
				Line:      4,
				Symbol:    "Target",
				Weight:    2,
				Hops:      1,
			},
		},
		Truncated:  true,
		TokenCount: 12,
	}
	gotNeighborhood, err := json.Marshal(neighborhood)
	if err != nil {
		t.Fatalf("json.Marshal neighborhood error: %v", err)
	}
	const wantNeighborhood = `{"target":"Target","target_files":["target.go"],"items":[{"direction":"caller","file":"caller.go","line":4,"symbol":"Target","weight":2,"hops":1}],"truncated":true,"token_count":12}`
	if string(gotNeighborhood) != wantNeighborhood {
		t.Fatalf("NeighborhoodResponse JSON mismatch\n got: %s\nwant: %s", gotNeighborhood, wantNeighborhood)
	}

	body := SymbolBodyResponse{
		File:       "target.go",
		Symbol:     "Target",
		StartLine:  3,
		EndLine:    4,
		Lines:      []string{"func Target() {", "\treturn"},
		Truncated:  true,
		TokenCount: 7,
	}
	gotBody, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal symbol body error: %v", err)
	}
	const wantBody = `{"file":"target.go","symbol":"Target","start_line":3,"end_line":4,"lines":["func Target() {","\treturn"],"truncated":true,"token_count":7}`
	if string(gotBody) != wantBody {
		t.Fatalf("SymbolBodyResponse JSON mismatch\n got: %s\nwant: %s", gotBody, wantBody)
	}
}
