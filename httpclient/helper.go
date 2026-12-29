package httpclient

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httputil"
	"net/textproto"
	"net/url"
	"path"
	"reflect"
	"strings"

	"xiaoshiai.cn/common/errors"
	"xiaoshiai.cn/common/log"
	"xiaoshiai.cn/common/meta"
	libreflect "xiaoshiai.cn/common/reflect"
)

type Request struct {
	Err          error
	Client       *http.Client
	RoundTripper http.RoundTripper
	BaseAddr     *url.URL
	Method       string
	Path         string
	Queries      url.Values
	Headers      http.Header
	Cookies      []http.Cookie
	ContentType  string
	// ContentLength overrides the body length inferred by net/http when positive.
	ContentLength int64
	Body          io.Reader
	GetBody       func() (io.ReadCloser, error)
	DecodeInto    any
	OnRequest     func(req *http.Request) error
	OnResponse    func(req *http.Request, resp *http.Response) error
	OnDecode      func(req *http.Request, resp *http.Response, into any) error
	Debug         bool
}

func BuildRequest(ctx context.Context, r Request) (*http.Request, error) {
	if r.Err != nil {
		return nil, r.Err
	}
	serveraddr := r.BaseAddr
	if serveraddr == nil {
		return nil, errors.NewBadRequest("empty base address on http request")
	}
	u := MergeURL(*serveraddr, r.Path, r.Queries)

	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), r.Body)
	if err != nil {
		return nil, err
	}
	if r.GetBody != nil {
		req.ContentLength = -1
		req.GetBody = r.GetBody
		req.Body, err = r.GetBody()
		if err != nil {
			return nil, err
		}
	}
	if r.ContentType != "" {
		req.Header.Set("Content-Type", r.ContentType)
	}
	if r.ContentLength > 0 {
		req.ContentLength = r.ContentLength
	}
	maps.Copy(req.Header, r.Headers)
	for _, v := range r.Cookies {
		req.AddCookie(&v)
	}
	if r.OnRequest != nil {
		if err := r.OnRequest(req); err != nil {
			return nil, err
		}
	}
	return req, nil
}

func Do(ctx context.Context, r Request) (*http.Response, error) {
	req, err := BuildRequest(ctx, r)
	if err != nil {
		return nil, err
	}
	log := log.FromContext(ctx)
	log.V(6).Info("http request", "method", req.Method, "url", req.URL.String(), "headers", req.Header)
	if r.Debug {
		if _, isbuffer := r.Body.(*bytes.Buffer); isbuffer {
			dump, err := httputil.DumpRequest(req, true)
			if err != nil {
				log.Error(err, "failed to dump request")
			} else {
				log.Info("http request", "dump", string(dump))
			}
		}
	}
	resp, err := GetClient(r.Client, r.RoundTripper).Do(req)
	if err != nil {
		return nil, err
	}
	log.V(6).Info("http response", "status", resp.StatusCode, "headers", resp.Header)
	if r.Debug {
		dump, err := httputil.DumpResponse(resp, true)
		if err != nil {
			log.Error(err, "failed to dump response")
		} else {
			log.Info("http response", "dump", string(dump))
		}
	}
	if r.OnResponse != nil {
		if err := r.OnResponse(req, resp); err != nil {
			return resp, err
		}
	}
	if r.DecodeInto != nil {
		if r.OnDecode == nil {
			return resp, DefaultDecodeFunc(req, resp, r.DecodeInto)
		}
		return resp, r.OnDecode(req, resp, r.DecodeInto)
	} else {
		return resp, nil
	}
}

func NewMultiFormData(data map[string]string) (io.Reader, string) {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for k, v := range data {
		writer.WriteField(k, v)
	}
	writer.Close()
	return body, writer.FormDataContentType()
}

type MultiFormPart struct {
	FieldName string
	Reader    io.Reader
	FileName  string
	Header    textproto.MIMEHeader
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

func escapeQuotes(s string) string {
	return quoteEscaper.Replace(s)
}

func NewMultiFormDataStream(data []MultiFormPart) (io.Reader, string) {
	piper, pipew := io.Pipe()
	mr := multipart.NewWriter(pipew)
	go func() {
		defer pipew.Close()
		defer mr.Close()
		for _, p := range data {
			h := make(textproto.MIMEHeader)
			if p.FieldName != "" {
				h.Set("Content-Disposition",
					fmt.Sprintf(`form-data; name="%s"`, escapeQuotes(p.FieldName)))
			}
			if p.FileName != "" {
				h.Set("Content-Disposition",
					fmt.Sprintf(`form-data; name="%s"; filename="%s"`, escapeQuotes(p.FieldName), escapeQuotes(p.FileName)))
				h.Set("Content-Type", "application/octet-stream")
			}
			for k, v := range p.Header {
				h[k] = v
			}
			part, err := mr.CreatePart(h)
			if err != nil {
				pipew.CloseWithError(err)
				return
			}
			if _, err := io.Copy(part, p.Reader); err != nil {
				pipew.CloseWithError(err)
				return
			}
		}
	}()
	return piper, mr.FormDataContentType()
}

func NewFormURLEncoded(data map[string]string) (io.Reader, string) {
	form := url.Values{}
	for k, v := range data {
		form.Add(k, v)
	}
	return bytes.NewBufferString(form.Encode()), "application/x-www-form-urlencoded"
}

func MergeURL(u url.URL, reqpath string, queries url.Values) *url.URL {
	if reqpath != "" {
		u.Path = path.Join(u.Path, reqpath)
	}
	existsQuery := u.Query()
	maps.Copy(existsQuery, queries)
	u.RawQuery = existsQuery.Encode()
	return &u
}

func GetClient(cli *http.Client, tp http.RoundTripper) *http.Client {
	if cli == nil {
		if tp == nil {
			return http.DefaultClient
		}
		return &http.Client{Transport: tp}
	}
	return cli
}

const (
	defaultMaxErrorBodyBytes    = 1 << 20
	defaultMaxResponseBodyBytes = 32 << 20
)

func readLimitedBody(body io.ReadCloser, limit int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(body, limit))
}

func DefaultDecodeFunc(req *http.Request, resp *http.Response, into any) error {
	if resp.Body != nil {
		defer resp.Body.Close()
	}
	if resp.StatusCode < http.StatusInternalServerError && resp.StatusCode >= http.StatusBadRequest {
		bytes, _ := readLimitedBody(resp.Body, defaultMaxErrorBodyBytes)
		return errors.NewBadRequest(string(bytes))
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		bytes, _ := readLimitedBody(resp.Body, defaultMaxErrorBodyBytes)
		return errors.NewInternalError(fmt.Errorf("status code: %d, message: %s", resp.StatusCode, string(bytes)))
	}
	if into == nil {
		return nil
	}
	switch into := into.(type) {
	case io.Writer:
		if resp.Body == nil {
			return nil
		}
		_, err := io.Copy(into, resp.Body)
		return err
	default:
		if resp.ContentLength == 0 || resp.Body == nil {
			return errors.NewInternalError(fmt.Errorf("empty response body"))
		}
		jsondata, err := readLimitedBody(resp.Body, defaultMaxResponseBodyBytes+1)
		if err != nil {
			return err
		}
		if int64(len(jsondata)) > defaultMaxResponseBodyBytes {
			return errors.NewInternalError(fmt.Errorf("response body exceeds %d bytes", defaultMaxResponseBodyBytes))
		}
		log.FromContext(req.Context()).V(6).Info("common http client response", "status", resp.StatusCode, "bytes", len(jsondata))
		if err := json.Unmarshal(jsondata, into); err != nil {
			return errors.NewInternalError(fmt.Errorf("failed to unmarshal response: %w", err))
		}
		return nil
	}
}

func ObjectToQuery(v any) url.Values {
	values := url.Values{}
	value := reflect.ValueOf(v)
	if !value.IsValid() {
		return values
	}
	if value.Kind() != reflect.Pointer {
		copy := reflect.New(value.Type()).Elem()
		copy.Set(value)
		value = copy
	}
	t := value.Type()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return values
	}
	_ = libreflect.WalkStructFields(t, func(name string, index []int, omitEmpty bool) error {
		field, ok := libreflect.FieldByIndex(value, index)
		if !ok || omitEmpty && field.IsZero() {
			return nil
		}
		encoded, err := queryValueStrings(field)
		if err != nil {
			return nil
		}
		for _, item := range encoded {
			values.Add(name, item)
		}
		return nil
	}, "query", "json")
	return values
}

func queryValueStrings(value reflect.Value) ([]string, error) {
	if !value.IsValid() || value.Kind() == reflect.Pointer && value.IsNil() ||
		value.Kind() == reflect.Interface && value.IsNil() {
		return nil, nil
	}
	if value.CanInterface() {
		if marshaler, ok := value.Interface().(encoding.TextMarshaler); ok {
			data, err := marshaler.MarshalText()
			return []string{string(data)}, err
		}
		if marshaler, ok := value.Interface().(json.Marshaler); ok {
			data, err := marshaler.MarshalJSON()
			return []string{string(data)}, err
		}
	}
	if value.Kind() != reflect.Pointer && value.CanAddr() && value.Addr().CanInterface() {
		if marshaler, ok := value.Addr().Interface().(encoding.TextMarshaler); ok {
			data, err := marshaler.MarshalText()
			return []string{string(data)}, err
		}
		if marshaler, ok := value.Addr().Interface().(json.Marshaler); ok {
			data, err := marshaler.MarshalJSON()
			return []string{string(data)}, err
		}
	}
	for value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface {
		if value.IsNil() {
			return nil, nil
		}
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.Slice, reflect.Array:
		result := make([]string, 0, value.Len())
		for i := 0; i < value.Len(); i++ {
			items, err := queryValueStrings(value.Index(i))
			if err != nil {
				return nil, err
			}
			result = append(result, items...)
		}
		return result, nil
	case reflect.Map, reflect.Struct:
		data, err := json.Marshal(value.Interface())
		return []string{string(data)}, err
	default:
		return []string{fmt.Sprint(value.Interface())}, nil
	}
}

func StatusOnResponse(req *http.Request, resp *http.Response) error {
	if resp.StatusCode < http.StatusBadRequest {
		return nil
	}
	reader := io.LimitReader(resp.Body, 1024)
	var cache bytes.Buffer
	statuserr := &errors.Status{}
	if err := json.NewDecoder(io.TeeReader(reader, &cache)).Decode(statuserr); err == nil {
		return statuserr
	}
	// read the rest of body
	io.Copy(&cache, reader)
	return errors.NewCustomError(resp.StatusCode, errors.StatusReasonUnknown, cache.String())
}

// ListOptionsToQuery serializes non-zero list values without selecting or
// normalizing pagination behavior.
func ListOptionsToQuery(options meta.ListOptions) url.Values {
	values := url.Values{}
	if options.Page != 0 {
		values.Set("page", fmt.Sprint(options.Page))
	}
	if options.Size != 0 {
		values.Set("size", fmt.Sprint(options.Size))
	}
	if options.Continue != "" {
		values.Set("continue", options.Continue)
	}
	if options.Limit != 0 {
		values.Set("limit", fmt.Sprint(options.Limit))
	}
	if options.Search != "" {
		values.Set("search", options.Search)
	}
	if options.Sort != "" {
		values.Set("sort", options.Sort)
	}
	if options.FieldSelector != "" {
		values.Set("fieldSelector", options.FieldSelector)
	}
	if options.LabelSelector != "" {
		values.Set("labelSelector", options.LabelSelector)
	}
	return values
}
