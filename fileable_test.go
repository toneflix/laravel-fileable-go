package fileable_test

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/toneflix/laravel-fileable-go"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

type upload struct {
	File *web.Upload `json:"file"`
	Old  string      `json:"old"`
}

func (f *upload) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.File, rule.Required))
}

type user struct {
	Avatar string
}

func (u *user) FileFields() []fileable.FileField {
	return []fileable.FileField{{Field: "image", Collection: "avatar", Value: u.Avatar}}
}

func saveTo(collection string) web.Handler {
	return func(r *web.Request) *web.Response {
		form, err := r.Validate[upload]()
		if err != nil {
			return web.Fail(err)
		}

		saved, err := fileable.From(r).Save(r, collection, form.File, form.Old)
		if err != nil {
			return web.Fail(err)
		}

		return web.Text(saved.NewName)
	}
}

func saveEncoded(r *web.Request) *web.Response {
	name, err := fileable.From(r).SaveEncoded(r, "default", r.FormValue("data"), "")
	if err != nil {
		return web.Fail(err)
	}

	return web.Text(name)
}

func newApp(t testing.TB, configure ...func(cfg *fileable.Config)) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{fileable.New(configure...)},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Post("/avatar", saveTo("avatar"))
				route.Post("/document", saveTo("private.files"))
				route.Post("/encoded", saveEncoded)
			},
		},
	}, laraveltest.FakeDisk("public", "local"))
}

func put(t testing.TB, client *laraveltest.Client, disk, path, contents string) {
	t.Helper()

	if err := storage.Use(disk).Put(client.Context(), path, []byte(contents)); err != nil {
		t.Fatal(err)
	}
}

func fixture(t testing.TB) []byte {
	t.Helper()

	contents, err := os.ReadFile("testdata/image.jpg")
	if err != nil {
		t.Fatal(err)
	}

	return contents
}

func TestUploadsAreSavedWithTheNamePattern(t *testing.T) {
	client := newApp(t)

	res := client.Upload("/avatar", nil, webtest.File{Field: "file", Name: "me.jpg", Content: fixture(t)}).AssertOK()

	if !regexp.MustCompile(`^[0-9]{9}_[0-9]{9}\.jpg$`).MatchString(res.Body) {
		t.Fatalf("unexpected name %q", res.Body)
	}

	client.Disk("public").AssertExists("avatars/" + res.Body)
}

func TestImagesAreCroppedToTheCollectionSize(t *testing.T) {
	client := newApp(t)

	name := client.Upload("/avatar", nil, webtest.FakeImage("file", "me.png", 640, 480)).AssertOK().Body

	contents, err := storage.Use("public").Get(client.Context(), "avatars/"+name)
	if err != nil {
		t.Fatal(err)
	}

	img, _, err := image.Decode(bytes.NewReader(contents))
	if err != nil {
		t.Fatal(err)
	}

	if size := img.Bounds().Size(); size.X != 400 || size.Y != 400 {
		t.Fatalf("expected 400x400, got %v", size)
	}
}

func TestSavingReplacesTheOldFileButKeepsDefaults(t *testing.T) {
	client := newApp(t)
	put(t, client, "public", "avatars/old.png", "old")
	put(t, client, "public", "avatars/default.png", "default")

	client.Upload("/avatar", url.Values{"old": {"old.png"}}, webtest.FakeImage("file", "a.png", 10, 10)).AssertOK()
	client.Upload("/avatar", url.Values{"old": {"default.png"}}, webtest.FakeImage("file", "a.png", 10, 10)).AssertOK()

	client.Disk("public").AssertMissing("avatars/old.png").AssertExists("avatars/default.png")
}

func TestSavingDispatchesFileSaved(t *testing.T) {
	client := newApp(t)
	dispatched := eventtest.New(client)

	client.Upload("/avatar", nil, webtest.FakeImage("file", "me.png", 10, 10)).AssertOK()

	dispatched.AssertDispatched(func(e fileable.FileSaved) bool {
		return e.Collection == "avatar" && e.FileName == "me.png" && e.FileInfo.IsImage
	})
}

func TestEncodedFilesAreSaved(t *testing.T) {
	client := newApp(t)
	png := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="

	name := client.Post("/encoded", url.Values{"data": {png}}).AssertOK().Body

	if !strings.HasSuffix(name, ".png") {
		t.Fatalf("unexpected name %q", name)
	}

	client.Disk("public").AssertExists("media/default/" + name)
}

func TestMediaURLsFallBackToDefaults(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	media := fileable.From(ctx)

	must := func(link string, err error) string {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}

		return link
	}

	if link := must(media.GetMedia(ctx, "avatar", "")); !strings.HasSuffix(link, "/media/default.png") {
		t.Fatalf("unexpected default %q", link)
	}

	put(t, client, "public", "avatars/default.png", "x")
	put(t, client, "public", "avatars/me.png", "x")

	checks := map[string]string{
		must(media.GetMedia(ctx, "avatar", "missing.png")):            "avatars/default.png",
		must(media.GetMedia(ctx, "avatar", "me.png")):                 "avatars/me.png",
		must(media.GetMedia(ctx, "default", "avatar:me.png")):         "avatars/me.png",
		must(media.GetMedia(ctx, "avatar", "https://cdn.test/a.png")): "https://cdn.test/a.png",
		must(media.DefaultMedia(ctx, "avatar")):                       "avatars/default.png",
	}
	for link, suffix := range checks {
		if !strings.HasSuffix(link, suffix) {
			t.Fatalf("expected %q to end with %q", link, suffix)
		}
	}

	if path := must(media.GetPath(ctx, "avatar", "gone.png")); path != "avatars/default.png" {
		t.Fatalf("unexpected path %q", path)
	}

	if exists, _ := media.Exists(ctx, "avatar", "me.png"); !exists {
		t.Fatal("expected me.png to exist")
	}

	if _, err := media.GetMedia(ctx, "nope", ""); err == nil {
		t.Fatal("expected an unknown collection error")
	}
}

func TestPrivateFilesAreServedThroughTheFileRoutes(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	put(t, client, "local", "files/images/me.png", "secret")
	put(t, client, "local", "files/doc.txt", "open")

	secure, err := fileable.From(ctx).GetMedia(ctx, "private.images", "me.png")
	if err != nil || !strings.Contains(secure, "/secure/files/") {
		t.Fatalf("unexpected secure link %q, %v", secure, err)
	}

	encoded := fileable.Base64URLEncode([]byte("files/images/me.png"))

	client.Get("/secure/files/"+encoded).
		AssertOK().
		AssertHeader("Access-Control-Allow-Origin", "*").
		AssertHeader("Cross-Origin-Resource-Policy", "cross-origin").
		AssertSee("secret")
	client.Get("/open/files/" + encoded).AssertNotFound()
	client.Get("/open/files/" + fileable.Base64URLEncode([]byte("files/doc.txt"))).AssertOK().AssertSee("open")
	client.Get("/secure/files/" + fileable.Base64URLEncode([]byte("other/x.txt"))).AssertNotFound()
}

func TestUploadsToPrivateCollectionsUseThePrivateDisk(t *testing.T) {
	client := newApp(t)

	name := client.Upload("/document", nil, webtest.FakeFile("file", "report.pdf", 2)).AssertOK().Body

	client.Disk("local").AssertExists("files/" + name)
}

func TestMediaInfoDescribesAFile(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	put(t, client, "public", "avatars/me.png", "1234")

	info, err := fileable.From(ctx).MediaInfo(ctx, "avatar", "me.png")
	if err != nil {
		t.Fatal(err)
	}

	if info.Ext != "png" || info.Type != "image" || info.Mime != "image/png" || info.Size != 4 ||
		info.Path != "avatars/me.png" || !info.IsImage ||
		!strings.Contains(info.DynamicLink, "/open/files/") || !strings.Contains(info.SecureLink, "/secure/files/") {
		t.Fatalf("unexpected info %+v", info)
	}

	remote, _ := fileable.From(ctx).MediaInfo(ctx, "avatar", "https://cdn.test/a.pdf")
	if remote.Type != "pdf" || remote.SecureLink != "https://cdn.test/a.pdf" {
		t.Fatalf("unexpected remote info %+v", remote)
	}
}

func TestResponsiveImagesAreResized(t *testing.T) {
	client := newApp(t)
	put(t, client, "public", "avatars/me.jpg", string(fixture(t)))

	res := client.Get("/images/responsive/xs/me.jpg").AssertOK().AssertHeader("Content-Type", "image/jpeg")

	img, _, err := image.Decode(strings.NewReader(res.Body))
	if err != nil {
		t.Fatal(err)
	}

	if size := img.Bounds().Size(); size.X != 431 || size.Y != 431 {
		t.Fatalf("expected 431x431, got %v", size)
	}

	client.Get("/images/responsive/xs/missing.jpg").AssertNotFound()
}

func TestModelsExposeTheirFiles(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	put(t, client, "public", "avatars/me.png", "x")
	u := &user{Avatar: "me.png"}

	link, err := fileable.MediaFile(ctx, u)
	if err != nil || !strings.HasSuffix(link, "avatars/me.png") {
		t.Fatalf("unexpected media file %q, %v", link, err)
	}

	files, _ := fileable.Files(ctx, u)
	details, _ := fileable.GetFiles(ctx, u)
	info, _ := fileable.MediaFileInfo(ctx, u)
	sizes, _ := fileable.ResponsiveImages(ctx, u)

	if !strings.HasSuffix(files["image"], "avatars/me.png") || details["image"].Path != "avatars/me.png" ||
		info["image"].Mime != "image/png" || !strings.HasSuffix(sizes["image"]["md"], "/images/responsive/md/me.png") {
		t.Fatalf("unexpected files %v %v %v %v", files, details, info, sizes)
	}

	if err := fileable.RemoveFiles(ctx, u); err != nil {
		t.Fatal(err)
	}

	client.Disk("public").AssertMissing("avatars/me.png")
}

func TestCollectionsCanBeAddedInCodeAndAtRuntime(t *testing.T) {
	client := newApp(t, func(cfg *fileable.Config) {
		cfg.Collections["dbconfig"] = fileable.Collection{Path: "storage/", Default: "default.png"}
	})
	ctx := client.Context()
	media := fileable.From(ctx)
	put(t, client, "public", "storage/default.png", "x")

	media.AddCollection("reports", fileable.Collection{Path: "reports/", Disk: "public"})

	link, err := media.DefaultMedia(ctx, "dbconfig")
	if err != nil || !strings.HasSuffix(link, "storage/default.png") {
		t.Fatalf("unexpected default %q, %v", link, err)
	}

	if _, ok := media.Collection("reports"); !ok {
		t.Fatal("expected the reports collection")
	}
}

func TestPatternsMakeMatchingNames(t *testing.T) {
	name := fileable.GenerateStringFromPattern("AAA-aa_000-XX?")

	if !regexp.MustCompile(`^[A-Z]{3}-[a-z]{2}_[0-9]{3}-[A-Za-z0-9]{2}$`).MatchString(name) {
		t.Fatalf("unexpected name %q", name)
	}

	decoded, ok := fileable.Base64URLDecode(fileable.Base64URLEncode([]byte("files/a?b.png")))
	if !ok || string(decoded) != "files/a?b.png" {
		t.Fatalf("unexpected round trip %q", decoded)
	}
}
