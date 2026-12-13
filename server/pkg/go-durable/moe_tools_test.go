package durable

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"math/rand/v2"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/node"
)

func TestMoeToolFSHandles(t *testing.T) {
	fs := newMoeToolFS()
	t.Cleanup(fs.close)
	cwd := t.TempDir()
	path := filepath.Join(cwd, "source")
	if err := os.WriteFile(path, []byte{0xff, 0, 'a'}, 0666); err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context, op, target, arg, code string) json.RawMessage {
		t.Helper()
		var reply struct {
			Code  string
			Value json.RawMessage
		}
		raw := fs.call(ctx, cwd, op, target, arg)
		if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Code != code {
			t.Fatalf("%s: expected code %q, got %s (%v)", op, code, raw, err)
		}
		return reply.Value
	}
	ctx := t.Context()
	var id string
	if err := json.Unmarshal(call(ctx, "open_read", "source", "binary", ""), &id); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" { // Windows may disallow renaming an open file.
		if err := os.Rename(path, path+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("new file"), 0666); err != nil {
			t.Fatal(err)
		}
	}
	if got := call(ctx, "read", id, "0:64", ""); string(got) != `"/wBh"` {
		t.Fatalf("read must use opened inode and preserve bytes: %s", got)
	}
	call(ctx, "read", id, "0:65537", "invalid")
	call(ctx, "open_read", ".", "binary", "is_directory")
	call(ctx, "open_read", "missing", "binary", "not_found")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	call(canceled, "open_write", "not-created", "", "aborted")
	call(canceled, "close", id, "", "")
	call(ctx, "read", id, "0:64", "invalid")
	if _, err := os.Stat(filepath.Join(cwd, "not-created")); !os.IsNotExist(err) {
		t.Fatalf("canceled write should not create a file: %v", err)
	}
	if err := json.Unmarshal(call(ctx, "open_read", "source", "binary", ""), &id); err != nil {
		t.Fatal(err)
	}
	file := fs.handle(id, false)
	fs.close()
	if _, err := file.Stat(); err == nil {
		t.Fatal("runtime teardown left an open file")
	}
	call(ctx, "open_read", "source", "binary", "aborted")
}

// Opt-in, like the other bundled-guest tests. Runs the exact Durable tools
// both with NodeExecutionEnv in Bun and the Go-backed env in moejs.
func TestMoeToolsGuest(t *testing.T) {
	if os.Getenv("PWK_MOEJS_TEST_TOOLS") != "1" {
		t.Skip("set PWK_MOEJS_TEST_TOOLS=1 with Bun and worker dependencies installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	tmp := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", tmp)
	} else {
		t.Setenv("HOME", tmp)
	}
	if err := os.Mkdir(filepath.Join(tmp, "skills"), 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "skills", "SKILL.md"), []byte("fixture skill\n"), 0666); err != nil {
		t.Fatal(err)
	}
	imageFile, err := os.Create(filepath.Join(tmp, "picture.png"))
	if err != nil {
		t.Fatal(err)
	}
	pic := image.NewNRGBA(image.Rect(0, 0, 300, 300))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range pic.Pix {
		pic.Pix[i] = byte(rng.Uint32())
	}
	err = png.Encode(imageFile, pic)
	if closeErr := imageFile.Close(); err != nil || closeErr != nil {
		t.Fatalf("image fixture: %v; %v", err, closeErr)
	}
	setup := func(name string) (cwd, outside string, links bool) {
		t.Helper()
		root := filepath.Join(tmp, name)
		cwd = filepath.Join(root, "workspace")
		outside = filepath.Join(root, "outside")
		for _, dir := range []string{cwd, outside} {
			if err := os.MkdirAll(dir, 0777); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(outside, "raw"), []byte("a\xff\x00b\n"), 0666); err != nil {
			t.Fatal(err)
		}
		for _, link := range [][2]string{{"alias", outside}, {"leaf", filepath.Join(outside, "raw")}, {"dangling", filepath.Join(outside, "new")}} {
			if err := os.Symlink(link[1], filepath.Join(cwd, link[0])); err != nil {
				if runtime.GOOS == "windows" {
					return cwd, outside, false
				}
				t.Fatal(err)
			}
		}
		return cwd, outside, true
	}
	bunCwd, bunOutside, bunLinks := setup("bun")
	cwd, outside, links := setup("moe")
	links = links && bunLinks
	adapter, err := filepath.Abs("../../../worker/moejs/tools.js")
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(tmp, "guest.js")
	if err := os.WriteFile(entry, []byte(`import { createMoeToolEnv, moeFileTools } from `+strconv.Quote(adapter)+`;
export async function test(env, outside, picture, skillURL, links) {
  const context = {};
  const api = { env, agent: async () => ({}) };
  const [read, edit, write] = moeFileTools.tools;
  const r = (path, args) => read.execute({ path, ...args }, api, context);
  const w = (path, content) => write.execute({ path, content }, api, context);
  const e = (path, oldText, newText) => edit.execute(edit.prepareArguments({path, oldText, newText}), api, context);
  const check = (condition, message) => { if (!condition) throw new Error(message); };
  const outcomes = [];
  const path = "nested/code.txt";
  outcomes.push(await w(path, "\ufefffirst\r\nsecond\r\nthird\r\n"));
  outcomes.push(await r("@" + path, { offset: 2, limit: 1 }));
  outcomes.push(await e(path, "first", "π"));
  check((await env.readTextFile(path, context)).value === "\ufeffπ\r\nsecond\r\nthird\r\n", "edit preserves BOM and CRLF");
  let overlap = false;
  try { await edit.execute({ path, edits: [{ oldText: "second", newText: "middle" }, { oldText: "second\nthird", newText: "last" }] }, api, context); }
  catch { overlap = true; }
  check(overlap && (await env.readTextFile(path, context)).value.includes("second\r\nthird"), "overlapping edit does not write");
  const big = "x".repeat(21844) + "🌞" + "é".repeat(200000) + "\n" + "row\n".repeat(5000) + "tail";
  await w(".env.local", big);
  check((await env.readTextFile(".env.local", context)).value === big, "large UTF-8 transfer");
  outcomes.push(await r(".env.local"));
  outcomes.push(await r(".env.local", { offset: 5001, limit: 2 }));
  outcomes.push(await e(".env.local", "tail", "end"));
  check((await r("~/skills/SKILL.md")).structuredOutput === "fixture skill\n", "home skill path");
  check((await r(skillURL)).structuredOutput === "fixture skill\n", "file URL path");
  outcomes.push(await r(picture));
  const image = outcomes.at(-1).structuredOutput;
  check(image?.mimeType === "image/png" && image.data.length > 350000, "multi-chunk image attachment");
  check((await r(outside + "/raw")).structuredOutput === "a\ufffd\0b\n", "malformed UTF-8 and NUL");
  if (links) {
    check((await env.fileInfo("leaf", context)).value.kind === "symlink", "lstat metadata");
    check((await env.canonicalPath("leaf", context)).value === (await env.canonicalPath("alias/raw", context)).value, "aliases share a canonical mutation key");
    check((await env.exists("dangling", context)).value, "dangling symlink exists");
    check((await env.canonicalPath("dangling", context)).error.code === "not_found", "dangling symlink realpath");
    outcomes.push(await e("leaf", "b", "B"));
    check((await r("../outside/raw")).structuredOutput === "a\ufffd\0B\n", "edit follows leaf symlink");
    await w("alias/new-parent/file", "through directory link");
    check((await r(outside + "/new-parent/file")).structuredOutput === "through directory link", "write follows parent symlink");
    await w("dangling", "created through leaf link");
    check((await r(outside + "/new")).structuredOutput === "created through leaf link", "write follows dangling leaf symlink");
    check((await env.fileInfo("dangling", context)).value.kind === "symlink", "write kept link");
  }
  check((await env.writeFile(path, "not written", { abortSignal: { aborted: true } })).error.code === "aborted", "abort");
  return JSON.stringify(outcomes);
}
export async function guest() {
  const env = createMoeToolEnv({ cwd: workspace, call: hostToolFS });
  const result = await test(env, fixtureOutside, fixturePicture, fixtureSkillURL, fixtureLinks);
  const abortSignal = { aborted: false };
  const cancelDuringOpen = createMoeToolEnv({ cwd: workspace, call: async (...args) => {
    const reply = await hostToolFS(...args);
    if (args[1] === "open_read") abortSignal.aborted = true;
    return reply;
  } });
  const canceled = await cancelDuringOpen.openBinaryReader("nested/code.txt", undefined, { abortSignal });
  if (canceled.ok || canceled.error.code !== "aborted") throw new Error("open was not aborted");
  return result;
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.ToSlash(filepath.Join(tmp, "skills", "SKILL.md"))
	if runtime.GOOS == "windows" {
		skillPath = "/" + skillPath
	}
	fixtureURL := (&url.URL{Scheme: "file", Path: skillPath}).String()
	picture := imageFile.Name()
	ref := filepath.Join(tmp, "reference.js")
	if err := os.WriteFile(ref, []byte(`import { NodeExecutionEnv } from `+strconv.Quote(filepath.Join(filepath.Dir(adapter), "../node_modules/@earendil-works/pi-durable/dist/env/node.js"))+`;
import { test } from "./guest.js";
const [cwd, outside, picture, skillURL, links] = process.argv.slice(2);
console.log(await test(new NodeExecutionEnv({ cwd }), outside, picture, skillURL, links === "true"));
`), 0600); err != nil {
		t.Fatal(err)
	}
	bun := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, "bun", append([]string{"--no-env-file"}, args...)...)
		cmd.Dir = tmp
		for _, key := range []string{"PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "TEMP", "TMP", "TMPDIR"} {
			if value, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Bun %s: %v\n%s", args[0], err, out)
		}
		return out
	}
	want := bun("run", ref, bunCwd, bunOutside, picture, fixtureURL, strconv.FormatBool(links))
	bundle := filepath.Join(tmp, "bundle.js")
	bun("build", entry, "--target=browser", "--outfile="+bundle)
	source, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := moejs.Compile("guest.js", string(source))
	if err != nil {
		t.Fatal(err)
	}
	fs := newMoeToolFS()
	defer fs.close()
	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 256 << 20})
	loop, err := eventloop.New(rt, eventloop.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer loop.Terminate()
	buffer, err := node.InstallLoop(loop, node.Options{Buffer: true})
	if err != nil {
		t.Fatal(err)
	}
	defer buffer.Close()
	for key, value := range map[string]any{
		"workspace": cwd, "fixtureOutside": outside, "fixturePicture": picture, "fixtureSkillURL": fixtureURL,
		"fixtureLinks": links, "hostToolFS": fs.native(ctx, loop),
	} {
		if err := rt.SetGlobal(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := rt.Load(mod); err != nil {
		t.Fatal(err)
	}
	fn, ok := rt.Export("guest")
	if !ok {
		t.Fatal("missing guest test export")
	}
	var result moejs.Value
	if err := loop.Run(func(rt *moejs.Runtime) error {
		result, err = rt.CallFunction(fn, moejs.Undefined())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if state, value, ok := moejs.PromiseResult(result); !ok || state != moejs.PromiseFulfilled {
		t.Fatalf("guest test: state %v, result %s", state, value.String())
	} else {
		var got, reference []any
		if err := json.Unmarshal([]byte(value.String()), &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(want, &reference); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(reference) {
			t.Fatalf("got %d results, want %d", len(got), len(reference))
		}
		for i := range got {
			if !reflect.DeepEqual(got[i], reference[i]) {
				t.Fatalf("tool result %d differs from Bun", i)
			}
		}
	}
	if len(fs.handles) != 0 {
		t.Fatal("guest leaked file handles")
	}
}
