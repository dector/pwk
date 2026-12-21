//go:build !js

package gallery

import (
	"bytes"
	"flag"
	"fmt"
	"html/template"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"pwk/ui/assets"
	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
)

var updateGalleryGoldens = flag.Bool("update-gallery-goldens", false, "refresh the gallery PNG baselines and HTML preview")

const (
	galleryGoldenDir = "../../docs/design"
	galleryGoldenCmd = "go test ./internal/gallery -run '^TestGalleryGoldens$' -update-gallery-goldens"
)

type galleryGoldenCase struct {
	ID, Label, PNG string
	Width, Height  int
	background     gui.Color
	view           func(*gui.Window) gui.View
}

type galleryGoldenGroup struct {
	ID, Label string
	Families  []galleryGoldenFamily
}

type galleryGoldenFamily struct {
	Label string
	Cases []galleryGoldenCase
}

const (
	goldenPadding = 20
	goldenScale   = 2 // Increase pixel density without changing the layout or preview size.
)

func TestGalleryGoldens(t *testing.T) {
	assets.RegisterFonts()
	groups := componentGoldenGroups()
	t.Run("components", func(t *testing.T) {
		for _, group := range groups {
			for _, family := range group.Families {
				for _, specimen := range family.Cases {
					t.Run(specimen.ID, func(t *testing.T) { checkGalleryGolden(t, specimen, gui.HAlignCenter) })
				}
			}
		}
	})

	var gallery galleryGoldenFamily
	for _, page := range galleryPages[1:] { // The first page is the combined overview.
		const width = 760
		g := newGallery(nil)
		g.page = page.id
		specimen := galleryGoldenCase{
			ID: page.id, Label: page.label, PNG: "golden/" + page.id + ".png",
			Width: width, Height: 320, background: zen.Surface.Color(),
			view: func(w *gui.Window) gui.View { return page.preview(g, w, width-2*goldenPadding) },
		}
		gallery.Cases = append(gallery.Cases, specimen)
		t.Run(specimen.ID, func(t *testing.T) { checkGalleryGolden(t, specimen, gui.HAlignStart) })
	}

	if t.Failed() {
		return
	}
	var index bytes.Buffer
	groups = append(groups, galleryGoldenGroup{ID: "gallery", Label: "Gallery", Families: []galleryGoldenFamily{gallery}})
	if err := galleryGoldenIndex.Execute(&index, groups); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(galleryGoldenDir, "index.html")
	if *updateGalleryGoldens {
		if err := os.WriteFile(indexPath, index.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read preview: %v; to generate it, run %s", err, galleryGoldenCmd)
	}
	if !bytes.Equal(got, index.Bytes()) {
		t.Fatalf("%s is out of date; run %s", indexPath, galleryGoldenCmd)
	}
}

func checkGalleryGolden(t *testing.T, specimen galleryGoldenCase, align gui.HorizontalAlign) {
	t.Helper()
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: specimen.Width, Height: specimen.Height})
	w.SetTheme(zen.Theme())
	t.Cleanup(func() { soft.Release(w) })
	w.SetView(func(w *gui.Window) gui.View {
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFill, Color: specimen.background,
			Padding: gui.PadAll(goldenPadding), SizeBorder: gui.NoBorder, HAlign: align, VAlign: gui.VAlignMiddle,
			Content: []gui.View{specimen.view(w)},
		})
	})

	golden := filepath.Join(galleryGoldenDir, specimen.PNG)
	if *updateGalleryGoldens {
		if err := soft.RenderToPNG(w, goldenScale, golden); err != nil {
			t.Fatal(err)
		}
		return
	}

	want := readGalleryGolden(t, golden)
	actual := filepath.Join(t.ArtifactDir(), specimen.ID+".png")
	if err := soft.RenderToPNG(w, goldenScale, actual); err != nil {
		t.Fatal(err)
	}
	if err := compareGalleryPixels(readGalleryGolden(t, actual), want); err != nil {
		t.Fatalf("%s: %v; rerun with -artifacts to keep the actual PNG, or accept intentional changes with %s", golden, err, galleryGoldenCmd)
	}
	if err := os.Remove(actual); err != nil {
		t.Fatal(err)
	}
}

func readGalleryGolden(t *testing.T, path string) image.Image {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read baseline: %v; to generate it, run %s", err, galleryGoldenCmd)
	}
	if bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/v1\n")) {
		t.Fatalf("%s is a Git LFS pointer; run git lfs pull to download the PNGs", path)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return img
}

func compareGalleryPixels(got, want image.Image) error {
	bounds := want.Bounds()
	if got.Bounds() != bounds {
		return fmt.Errorf("size got %v, want %v", got.Bounds().Size(), bounds.Size())
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			gr, gg, gb, ga := got.At(x, y).RGBA()
			wr, wg, wb, wa := want.At(x, y).RGBA()
			if gr != wr || gg != wg || gb != wb || ga != wa {
				return fmt.Errorf("first differing pixel at (%d, %d)", x, y)
			}
		}
	}
	return nil
}

// The component fixtures and desktop catalog also drive the static HTML index.
var galleryGoldenIndex = template.Must(template.New("gallery").Parse(`<!doctype html>
<!-- Generated by TestGalleryGoldens; edit the template in gallery_golden_test.go. -->
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Graphite Zen · Component baselines</title>
  <style>
    :root { color-scheme: dark; font-family: system-ui, sans-serif; background: #111214; color: #e4e6eb; }
    body { max-width: 90rem; margin: auto; padding: 2rem clamp(1rem, 4vw, 3rem); }
    h1 { margin: 0; }
    header p { color: #bcc1ca; }
    .layout { display: grid; grid-template-columns: 12rem minmax(0, 1fr); align-items: start; gap: 1.5rem; }
    nav { position: sticky; top: 1rem; display: grid; gap: .25rem; padding: .5rem; background: #191b1e; border-radius: .75rem; }
    nav a { padding: .55rem .75rem; border-radius: .45rem; color: #c1cfe5; text-decoration: none; }
    nav a:hover { background: #23262a; }
    nav a[aria-current] { background: #2f353e; color: #eceef1; font-weight: 600; }
    section h2 { margin: 0 0 1rem; }
    section:not([hidden]) ~ section:not([hidden]) { margin-top: 2rem; }
    .family + .family { margin-top: 1.75rem; }
    .family h3 { margin: 0 0 .75rem; color: #c1cfe5; }
    .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, var(--card-width, 16rem)), 1fr)); gap: 1rem; }
    #gallery { --card-width: 28rem; }
    @media (max-width: 42rem) {
      .layout { grid-template-columns: 1fr; }
      nav { position: static; display: flex; flex-wrap: wrap; }
    }
    figure { margin: 0; background: #191b1e; border-radius: .75rem; overflow: hidden; }
    figcaption { padding: .8rem 1rem; font-weight: 600; }
    a { display: block; }
    a:focus-visible { outline: 2px solid #c1cfe5; outline-offset: -2px; }
    img { display: block; width: 100%; height: auto; }
  </style>
</head>
<body>
  <header>
    <h1>Graphite Zen</h1>
    <p>Desktop baselines rendered with go-gui’s software backend. Open any image to see it at full size.</p>
  </header>
  <div class="layout">
    <nav aria-label="Preview groups">
{{- range .}}
      <a href="#{{.ID}}">{{.Label}}</a>
{{- end}}
    </nav>
    <main>
{{- range .}}
      <section id="{{.ID}}" aria-labelledby="{{.ID}}-title">
        <h2 id="{{.ID}}-title">{{.Label}}</h2>
{{- range .Families}}
        <div class="family">
{{- if .Label}}
          <h3>{{.Label}}</h3>
{{- end}}
          <div class="grid">
{{- range .Cases}}
            <figure>
              <figcaption>{{.Label}}</figcaption>
              <a href="{{.PNG}}"><img src="{{.PNG}}" alt="{{.Label}} specimen" loading="lazy" width="{{.Width}}" height="{{.Height}}"></a>
            </figure>
{{- end}}
          </div>
        </div>
{{- end}}
      </section>
{{- end}}
    </main>
  </div>
  <script>
    const links = Array.from(document.querySelectorAll('nav a'));
    function selectGroup() {
      const active = links.find(link => link.hash === location.hash) || links[0];
      for (const link of links) {
        const selected = link === active;
        document.getElementById(link.hash.slice(1)).hidden = !selected;
        if (selected) link.setAttribute('aria-current', 'location');
        else link.removeAttribute('aria-current');
      }
    }
    window.addEventListener('hashchange', selectGroup);
    selectGroup();
  </script>
</body>
</html>
`))
