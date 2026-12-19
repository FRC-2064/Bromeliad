package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const sampleTour = `{"team":"2064","pages":[{"title":"Drive","image":"gear.png"}]}`

func testPresenter(t *testing.T, edit bool) (*os.Root, http.Handler) {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	if err := root.WriteFile("tour.json", []byte(sampleTour), 0644); err != nil {
		t.Fatal(err)
	}
	handler, err := PresenterHandler(root, edit)
	if err != nil {
		t.Fatal(err)
	}
	return root, handler
}

func presenterRequest(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Bromeliad-Editor", "1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestPresenterReadOnly(t *testing.T) {
	_, handler := testPresenter(t, false)
	for _, path := range []string{"/api/pit/config", "/api/events", "/presenter/edit", "/api/presenter/media/tour.json", "/api/presenter/media/..%2Fsecret.jpg"} {
		if r := presenterRequest(handler, "GET", path, ""); r.Code != 404 {
			t.Errorf("%s = %d", path, r.Code)
		}
	}
	if r := presenterRequest(handler, "GET", "/api/presenter", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"editable":false`) {
		t.Fatal(r.Body.String())
	}
	for _, method := range []string{"PUT", "POST"} {
		for _, path := range []string{"/api/presenter", "/api/presenter/media?name=test.png"} {
			if r := presenterRequest(handler, method, path, sampleTour); r.Code < 400 {
				t.Errorf("accepted %s %s", method, path)
			}
		}
	}
}

func TestPresenterEditor(t *testing.T) {
	root, handler := testPresenter(t, true)
	const endpoint = "/api/presenter"
	const upload = endpoint + "/media?name=render.png"
	req := httptest.NewRequest("POST", upload, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("missing editor header accepted: %d", rec.Code)
	}
	if r := presenterRequest(handler, "POST", upload, "<html>"); r.Code != 400 {
		t.Fatal("accepted invalid image")
	}
	if r := presenterRequest(handler, "POST", endpoint+"/media?name=robot.glb", "glTF"); r.Code != 400 {
		t.Fatal("accepted truncated GLB")
	}
	const png = "\x89PNG\r\n\x1a\n"
	result := presenterRequest(handler, "POST", upload, png)
	var file struct {
		Name string `json:"name"`
	}
	if result.Code != 201 || json.Unmarshal(result.Body.Bytes(), &file) != nil || !strings.HasSuffix(file.Name, ".png") {
		t.Fatal(result.Body.String())
	}
	if r := presenterRequest(handler, "GET", endpoint+"/media/"+file.Name, ""); r.Code != 200 || r.Body.String() != png || r.Header().Get("Content-Type") != "image/png" {
		t.Fatal("media retrieval failed")
	}
	for _, invalid := range []string{
		sampleTour,
		`{"team":"2064","pages":[]}`,
		strings.Replace(sampleTour, "gear.png", "../x.png", 1),
		strings.Replace(sampleTour, "gear.png", file.Name+`","onshape":"https://onshape.com.example.org/docs`, 1),
	} {
		if r := presenterRequest(handler, "PUT", endpoint, invalid); r.Code != 400 {
			t.Errorf("accepted %s", invalid)
		}
	}
	if data, err := root.ReadFile("tour.json"); err != nil || string(data) != sampleTour {
		t.Fatal("invalid edits changed tour.json")
	}
	next := strings.Replace(sampleTour, "gear.png", file.Name+`","onshape":"https://cad.onshape.com/documents/abc`, 1)
	if r := presenterRequest(handler, "PUT", endpoint, next); r.Code != 204 {
		t.Fatal(r.Body.String())
	}
	restarted, err := PresenterHandler(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if r := presenterRequest(restarted, "GET", endpoint, ""); !strings.Contains(r.Body.String(), file.Name) {
		t.Fatal("saved image lost after restart")
	}
}
