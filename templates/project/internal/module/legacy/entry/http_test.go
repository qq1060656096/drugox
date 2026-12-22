package entry

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"

	"github.com/qq1060656096/drugox/templates/project/internal/module/legacy/service"
)

// TestPoints 按示例的步骤调用模拟的接口：重复的借阅只加一次分，没登记的读者被拒绝，登记后再调成功。
func TestPoints(t *testing.T) {
	r := chi.NewRouter()
	NewHTTP(service.NewPointService()).Routes(r)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code, strings.TrimSpace(w.Body.String())
	}

	steps := []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"POST", "/legacy/points", `{"loan_id":"L-1001","reader":"R-1"}`, 200, `{"code":0}`},
		{"POST", "/legacy/points", `{"loan_id":"L-1001","reader":"R-1"}`, 200, `{"code":0}`},
		{"POST", "/legacy/points", `{"loan_id":"L-1002","reader":"R-9"}`, 422, `{"code":1002,"msg":"reader not found: R-9"}`},
		{"POST", "/legacy/points", `{"reader":"R-1"}`, 422, `{"code":1001,"msg":"loan_id and reader are required"}`},
		{"PUT", "/legacy/readers/R-9", "", 200, `{"code":0}`},
		{"PUT", "/legacy/readers/R-1", "", 200, `{"code":0}`},
		{"POST", "/legacy/points", `{"loan_id":"L-1002","reader":"R-9"}`, 200, `{"code":0}`},
		{"GET", "/legacy/readers", "", 200, `{"items":[{"reader":"R-1","points":10},{"reader":"R-2","points":0},{"reader":"R-9","points":10}]}`},
	}
	for _, s := range steps {
		status, body := call(s.method, s.path, s.body)
		assert.Equal(t, s.status, status, "%s %s %s", s.method, s.path, s.body)
		assert.JSONEq(t, s.want, body, "%s %s %s", s.method, s.path, s.body)
	}
	status, _ := call(http.MethodPost, "/legacy/points", "{")
	assert.Equal(t, http.StatusBadRequest, status)
}
