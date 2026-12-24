// Copyright 2023 The Kubegems Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package api

import (
	"net/http"
	"strings"
	"time"

	"xiaoshiai.cn/common/log"
)

type Filter interface {
	Process(w http.ResponseWriter, r *http.Request, next http.Handler)
}

type FilterFunc func(w http.ResponseWriter, r *http.Request, next http.Handler)

func (f FilterFunc) Process(w http.ResponseWriter, r *http.Request, next http.Handler) {
	f(w, r, next)
}

type Filters []Filter

func (fs Filters) Process(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if len(fs) == 0 {
		next.ServeHTTP(w, r)
		return
	}
	fs[0].Process(w, r, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs[1:].Process(w, r, next)
	}))
}

func NewCORSFilter() Filter {
	return FilterFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		orgin := r.Header.Get("Origin")
		if orgin == "" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", orgin)
		w.Header().Set("Access-Control-Allow-Methods", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		exposeHeaders := w.Header().Values("Access-Control-Expose-Headers")
		var tokens []string
		seen := make(map[string]bool)
		found := false
		for _, value := range exposeHeaders {
			for _, token := range strings.Split(value, ",") {
				token = strings.TrimSpace(token)
				if token == "" {
					continue
				}
				key := strings.ToLower(token)
				if !seen[key] {
					seen[key] = true
					tokens = append(tokens, token)
				}
				if key == strings.ToLower(RequestIDHeader) {
					found = true
				}
			}
		}
		if !found {
			tokens = append(tokens, RequestIDHeader)
		}
		if len(tokens) > 0 {
			w.Header().Set("Access-Control-Expose-Headers", strings.Join(tokens, ", "))
		}
		next.ServeHTTP(w, r)
	})
}

func NewConditionFilter(cond func(r *http.Request) bool, filter Filter) Filter {
	return FilterFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if cond(r) {
			filter.Process(w, r, next)
		} else {
			next.ServeHTTP(w, r)
		}
	})
}

func NoopFilter() Filter {
	return FilterFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		next.ServeHTTP(w, r)
	})
}

func LoggingFilter(log log.Logger) Filter {
	return FilterFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		start := time.Now()
		// simply set the start time in the context, it init the filter context
		// so that we can use it in other filters
		r = r.WithContext(SetContextValue(r.Context(), "start-time", start))
		next.ServeHTTP(w, r)
		reqpath := r.URL.Path
		i := strings.Index(reqpath, "?")
		if i != -1 {
			reqpath = reqpath[:i]
		}
		auditlog := AuditLogFromContext(r.Context())
		if auditlog != nil && auditlog.Response.StatusCode != 0 {
			log.Info(reqpath, "method", r.Method, "service", auditlog.Service, "ip", auditlog.Request.ClientIP, "status", auditlog.Response.StatusCode, "duration", time.Since(start).String())
		} else {
			log.Info(reqpath, "method", r.Method, "remote", r.RemoteAddr, "duration", time.Since(start).String())
		}
	})
}
