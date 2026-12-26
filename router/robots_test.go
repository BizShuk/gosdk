package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRobots_RendersGroups(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()

	err := Robots(engine,
		Comment("套用至所有爬蟲"),
		UserAgent("*"),
		Disallow("/admin/"),
		Disallow("/private/"),
		Allow("/admin/public-info.html"),
		Comment("指定給 Google 爬蟲"),
		UserAgent("Googlebot"),
		Disallow("/temp/"),
		Comment("提供網站地圖位置"),
		Sitemap("https://example.com/sitemap.xml"),
	)
	if err != nil {
		t.Fatalf("Robots: %v", err)
	}

	want := strings.Join([]string{
		"# 套用至所有爬蟲",
		"User-agent: *",
		"Disallow: /admin/",
		"Disallow: /private/",
		"Allow: /admin/public-info.html",
		"",
		"# 指定給 Google 爬蟲",
		"User-agent: Googlebot",
		"Disallow: /temp/",
		"",
		"# 提供網站地圖位置",
		"Sitemap: https://example.com/sitemap.xml",
		"",
	}, "\n")

	req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("content-type %q", got)
	}
	if rec.Body.String() != want {
		t.Fatalf("body\n%s\nwant\n%s", rec.Body.String(), want)
	}

	head := httptest.NewRequest(http.MethodHead, "/robots.txt", nil)
	headRec := httptest.NewRecorder()
	engine.ServeHTTP(headRec, head)
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD status %d", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD body %q", headRec.Body.String())
	}
	if got := headRec.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("HEAD content-type %q", got)
	}
}

func TestRobots_RejectsEmptyAndOrphanRules(t *testing.T) {
	gin.SetMode(gin.TestMode)

	if err := Robots(gin.New()); err == nil {
		t.Fatal("empty options returned nil")
	}
	if err := Robots(gin.New(), Disallow("/")); err == nil {
		t.Fatal("disallow without user-agent returned nil")
	}
	if err := Robots(gin.New(), UserAgent(" ")); err == nil {
		t.Fatal("blank user-agent returned nil")
	}
	if err := Robots(gin.New(), UserAgent("*"), Sitemap("not a url")); err == nil {
		t.Fatal("relative sitemap returned nil")
	}
	if err := Robots(nil, UserAgent("*"), Disallow("/")); err == nil {
		t.Fatal("nil engine returned nil")
	}
}
