package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/adapters/localsession"
	"runfoundry/internal/domain/entity"
)

var testSessionKey = []byte("0123456789abcdef0123456789abcdef")

// sessionHandler sends every request with the local session cookie, as
// the browser of the OS user who ran runfoundry open does; inner is the
// handler without it.
type sessionHandler struct{ inner http.Handler }

func (s sessionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.AddCookie(&http.Cookie{Name: localsession.CookieName, Value: localsession.CookieValue(testSessionKey)})
	s.inner.ServeHTTP(w, r)
}

func signedIn(h http.Handler) http.Handler { return sessionHandler{inner: h} }

func TestLocalSessionSignIn(t *testing.T) {
	h, store := modelHandler(&modelStartRecorder{}, "")
	anonymous := h.(sessionHandler).inner

	// Without the cookie there is no principal: preferences answer 401 and
	// /api/info says so.
	recorder, body := doJSON(t, anonymous, http.MethodPut, "/api/preferences/model", `{"modelId":"claude:opus"}`)
	if recorder.Code != http.StatusUnauthorized || body["code"] != codeUnauthorized {
		t.Fatalf("anonymous put: %d %s", recorder.Code, recorder.Body)
	}
	if _, body = doJSON(t, anonymous, http.MethodGet, "/api/info", ""); body["signedIn"] != false {
		t.Fatalf("anonymous info: %v", body)
	}
	if len(store.saved) != 0 {
		t.Fatalf("saved = %+v", store.saved)
	}
	// A forged cookie does not help.
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7340/api/preferences/model", nil)
	request.AddCookie(&http.Cookie{Name: localsession.CookieName, Value: localsession.CookieValue([]byte("another key, another key, abcdef"))})
	forged := httptest.NewRecorder()
	anonymous.ServeHTTP(forged, request)
	if forged.Code != http.StatusUnauthorized {
		t.Fatalf("forged cookie: %d", forged.Code)
	}

	// Bad and expired codes are refused.
	for _, code := range []string{"", "nope", localsession.LoginCode(testSessionKey, time.Now().Add(-time.Hour))} {
		recorder := httptest.NewRecorder()
		anonymous.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7340/auth/local?code="+code, nil))
		if recorder.Code != http.StatusUnauthorized || len(recorder.Result().Cookies()) != 0 {
			t.Fatalf("code %q: %d %v", code, recorder.Code, recorder.Result().Cookies())
		}
	}
	// A fresh code sets an HttpOnly, SameSite=Strict cookie and redirects.
	login := httptest.NewRecorder()
	anonymous.ServeHTTP(login, httptest.NewRequest(http.MethodGet,
		"http://127.0.0.1:7340/auth/local?code="+localsession.LoginCode(testSessionKey, time.Now()), nil))
	cookies := login.Result().Cookies()
	if login.Code != http.StatusSeeOther || login.Header().Get("Location") != "/" || len(cookies) != 1 {
		t.Fatalf("login: %d %v %v", login.Code, login.Header(), cookies)
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Value != localsession.CookieValue(testSessionKey) {
		t.Fatalf("cookie = %+v", cookie)
	}
	request = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:7340/api/preferences/model", strings.NewReader(`{"modelId":"claude:opus"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	saved := httptest.NewRecorder()
	anonymous.ServeHTTP(saved, request)
	if saved.Code != http.StatusOK || store.saved[entity.LocalPrincipal].ModelID != "claude:opus" {
		t.Fatalf("signed-in put: %d %s", saved.Code, saved.Body)
	}
	if _, body = doJSON(t, h, http.MethodGet, "/api/info", ""); body["signedIn"] != true {
		t.Fatalf("signed-in info: %v", body)
	}
}

// Without a session key (and no token) nobody is authenticated, and there
// is no sign-in endpoint.
func TestNoSessionKeyMeansNoPrincipal(t *testing.T) {
	h := New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}})
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7340/api/info", nil))
	if !strings.Contains(recorder.Body.String(), `"signedIn":false`) {
		t.Fatalf("info: %s", recorder.Body)
	}
}
