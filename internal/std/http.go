package std

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/dihedron/quarterback/pkg/sdk"
)

// maxBody caps the answer of http.get and http.request.
const maxBody = 4 << 20

type getIn struct {
	URL     string                `quarterback:"url,required"`
	Headers map[string]string     `quarterback:"headers"`
	Secrets map[string]sdk.Secret `quarterback:"secret_headers" doc:"headers that are secrets, such as Authorization"`
	OK      []int                 `quarterback:"ok_codes" doc:"statuses that are a success (default: 200 to 299)"`
}

type requestIn struct {
	URL     string                `quarterback:"url,required"`
	Method  string                `quarterback:"method,enum=GET|HEAD|POST|PUT|PATCH|DELETE,default=POST"`
	Headers map[string]string     `quarterback:"headers"`
	Secrets map[string]sdk.Secret `quarterback:"secret_headers" doc:"headers that are secrets, such as Authorization"`
	Body    []byte                `quarterback:"body"`
	OK      []int                 `quarterback:"ok_codes" doc:"statuses that are a success (default: 200 to 299)"`
}

type responseOut struct {
	Status  int               `quarterback:"status"`
	Headers map[string]string `quarterback:"headers" doc:"names in lower case"`
	Body    string            `quarterback:"body" doc:"as text; bytes that are not UTF-8 are replaced"`
}

func httpOps() []sdk.Operation {
	get := func(ctx sdk.Ctx, in getIn) (responseOut, error) {
		return request(ctx, requestIn{URL: in.URL, Method: http.MethodGet, Headers: in.Headers, Secrets: in.Secrets, OK: in.OK})
	}
	return []sdk.Operation{
		sdk.LocalOp[getIn, responseOut]{
			Name: "get", Doc: "Read a URL from the controller; it changes nothing", Idempotent: true,
			Check: func(ctx sdk.Ctx, in getIn) (sdk.Plan[responseOut], error) {
				out, err := get(ctx, in)
				return sdk.Plan[responseOut]{Out: out}, err
			},
			// never called: Check finds no change
			Apply: func(ctx sdk.Ctx, in getIn, _ sdk.Plan[responseOut]) (responseOut, error) { return get(ctx, in) },
		},
		sdk.LocalOp[requestIn, responseOut]{
			Name: "request", Doc: "Send a request from the controller; it always counts as a change",
			Apply: func(ctx sdk.Ctx, in requestIn, _ sdk.Plan[responseOut]) (responseOut, error) { return request(ctx, in) },
		},
	}
}

// open sends a request; the caller closes the body.
func open(ctx context.Context, in requestIn) (*http.Response, error) {
	u, err := url.Parse(in.URL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, invalid("url: want http:// or https://")
	}
	r, err := http.NewRequestWithContext(ctx, in.Method, in.URL, strings.NewReader(string(in.Body)))
	if err != nil {
		return nil, invalid("%v", err)
	}
	for k, v := range in.Headers {
		r.Header.Set(k, v)
	}
	for k, v := range in.Secrets {
		r.Header.Set(k, string(v))
	}
	client := &http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("more than 10 redirects")
		}
		// the library keeps custom headers on a redirect to another host
		if first := via[0].URL; next.URL.Host != first.Host || next.URL.Scheme != first.Scheme {
			for k := range in.Secrets {
				next.Header.Del(k)
			}
		}
		return nil
	}}
	resp, err := client.Do(r) //nolint:bodyclose // the caller does
	if err != nil {
		return nil, sdk.Errorf("http", "%v", err)
	}
	return resp, nil
}

func request(ctx context.Context, in requestIn) (responseOut, error) {
	resp, err := open(ctx, in)
	if err != nil {
		return responseOut{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return responseOut{}, sdk.Errorf("http", "%s: %v", in.URL, err)
	}
	if len(b) > maxBody {
		return responseOut{}, sdk.Errorf("too_large", "%s: the answer is larger than %d bytes", in.URL, maxBody)
	}
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if len(in.OK) > 0 {
		ok = slices.Contains(in.OK, resp.StatusCode)
	}
	if !ok {
		said := strings.TrimSpace(strings.ToValidUTF8(string(b[:min(len(b), 300)]), ""))
		if said != "" {
			said = ": " + said
		}
		return responseOut{}, sdk.Errorf("http_status", "%s %s: %s%s", in.Method, in.URL, resp.Status, said)
	}
	out := responseOut{Status: resp.StatusCode, Headers: map[string]string{}, Body: string(b)}
	for k, v := range resp.Header {
		out.Headers[strings.ToLower(k)] = strings.Join(v, ", ")
	}
	return out, nil
}

type downloadIn struct {
	URL      string                `quarterback:"url,required"`
	Dest     sdk.Path              `quarterback:"dest,required" doc:"the file on the host; its directory must exist"`
	SHA256   string                `quarterback:"sha256" doc:"its checksum, required unless insecure"`
	Insecure bool                  `quarterback:"insecure" doc:"accept any content; a file that is there already is kept"`
	Via      string                `quarterback:"via,enum=controller|target,default=controller" doc:"who downloads it; target needs curl or wget there"`
	Headers  map[string]sdk.Secret `quarterback:"secret_headers" doc:"headers that are secrets, such as Authorization; controller only"`
	Mode     string                `quarterback:"mode" doc:"octal, such as \"0755\" (default: as it is; 0644 for a new file)"`
	Owner    string                `quarterback:"owner"`
	Group    string                `quarterback:"group"`
}

var sumPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func fileDownload(ctx sdk.Ctx, h sdk.Host, in downloadIn) (p sdk.Plan[fileOut], _ func(*fileOut) error, err error) {
	want := strings.ToLower(in.SHA256)
	switch {
	case want == "" && !in.Insecure:
		return p, nil, invalid("want sha256, or insecure = True to accept any content")
	case want != "" && !sumPattern.MatchString(want):
		return p, nil, invalid("sha256: want 64 hexadecimal digits")
	case len(in.Headers) > 0 && in.Via == "target":
		return p, nil, invalid("secret_headers are for via = \"controller\"")
	}
	a, err := attrsOf(in.Mode, in.Owner, in.Group)
	if err != nil {
		return p, nil, err
	}
	s, err := look(ctx, h, in.Dest, true)
	if err == nil {
		err = s.regular(in.Dest)
	}
	if err != nil {
		return p, nil, err
	}
	p.Out = fileOut{Path: string(in.Dest), SHA256: want}
	same := s.Type == "file" && (want == "" || s.Sum == want)
	if same {
		p.Out.SHA256 = s.Sum
	}
	if s.Type == "file" {
		p.Diff = a.changes(in.Dest, s)
	}
	p.Changed = !same || p.Diff != ""
	if !same {
		p.Diff += fmt.Sprintf("%s: download %s\n", in.Dest, in.URL)
	}
	full := a.over(s, "644")
	return p, func(out *fileOut) error {
		switch {
		case same:
			return set(ctx, h, "attrs", in.Dest, a.mode, a.chown())
		case s.place(in.Dest) != nil:
			return s.place(in.Dest)
		case in.Via == "target":
			o, err := do(ctx, h, sdk.Script{Name: "file_download", Args: []string{in.URL, string(in.Dest), full.mode, full.chown(), want}})
			if err == nil {
				out.SHA256 = o.Get("sha256")
			}
			return err
		}
		return pass(ctx, h, in, want, full, out)
	}, nil
}

// pass downloads to the controller, checks and sends on.
func pass(ctx sdk.Ctx, h sdk.Host, in downloadIn, want string, a attributes, out *fileOut) error {
	resp, err := open(ctx, requestIn{URL: in.URL, Method: http.MethodGet, Secrets: in.Headers})
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return sdk.Errorf("http_status", "GET %s: %s", in.URL, resp.Status)
	}
	f, err := os.CreateTemp("", "quarterback-download-*")
	if err != nil {
		return sdk.Errorf("local_file", "%v", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return sdk.Errorf("http", "%s: %v", in.URL, err)
	}
	out.SHA256 = hex.EncodeToString(sum.Sum(nil))
	if want != "" && out.SHA256 != want {
		return sdk.Errorf("checksum", "%s has the checksum %s, not %s", in.URL, out.SHA256, want)
	}
	return put(ctx, h, f.Name(), string(in.Dest), a)
}
