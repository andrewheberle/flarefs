package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// answering503 answers 503 to everything.
func answering503(w http.ResponseWriter, _ *http.Request) {
	s3Error(w, http.StatusServiceUnavailable, "SlowDown", "no")
}

// until returns a fault that answers with during for d, counted from now.
func until(d time.Duration, during func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request, int) bool {
	start := time.Now()
	return func(w http.ResponseWriter, r *http.Request, _ int) bool {
		if time.Since(start) >= d {
			return false
		}
		during(w, r)
		return true
	}
}

func hanging(_ http.ResponseWriter, r *http.Request) { hang(r) }

// TestBucketNeverAnswers checks when a bucket that has never answered is given
// up on, also by a command that only reads.
func TestBucketNeverAnswers(t *testing.T) {
	// Connecting takes long to end by itself, as when something drops what's sent.
	dropped := func(ctx context.Context, _, _ string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	// It connects, and nothing is ever read.
	silent := func(context.Context, string, string) (net.Conn, error) {
		ours, _ := net.Pipe()
		return ours, nil
	}
	const late = "using the bucket: it didn't answer in time"
	for _, tt := range []struct {
		name        string
		network     *s3Network
		dial        func(ctx context.Context, network, addr string) (net.Conn, error)
		least, most time.Duration
		want        string
	}{
		{"takes requests", &s3Network{handler: http.HandlerFunc(hanging)}, nil, 30 * time.Second, 30 * time.Second, late},
		{"reads nothing", &s3Network{}, silent, 30 * time.Second, 30 * time.Second, late},
		{"never sets up TLS", &s3Network{secure: true}, silent, 30 * time.Second, 30 * time.Second, late + ", and the try before failed: connecting took too long"},
		{"drops traffic", &s3Network{}, dropped, 30 * time.Second, 30 * time.Second, late},
		{"refuses", &s3Network{dialFault: func() error { return syscall.ECONNREFUSED }}, nil, 25 * time.Second, 30 * time.Second, late + ", and the last try failed: connection refused"},
		{"a page that isn't S3's", &s3Network{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") })}, nil, 25 * time.Second, 30 * time.Second, "using the bucket: its answer isn't one that S3 gives"},
		{"has no host", &s3Network{dialFault: func() error {
			return &net.OpError{Op: "dial", Err: &net.DNSError{Name: "s3.example.com", IsNotFound: true}}
		}}, nil, 0, 0, `using the bucket: there's no host named "s3.example.com": check the endpoint`},
		{"lookups time out", &s3Network{dialFault: func() error {
			return &net.OpError{Op: "dial", Err: &net.DNSError{Name: "s3.example.com", IsTimeout: true}}
		}}, nil, 25 * time.Second, 30 * time.Second, late + ", and the last try failed: looking up its address took too long"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log, _ := logOf()
				s, b := tt.network.open(t, 1, log)
				if tt.dial != nil {
					s.dial = tt.dial
				}
				start := time.Now()
				_, err := newBucketReader(t.Context(), s, b, log)
				if took := time.Since(start); took < tt.least || took > tt.most {
					t.Errorf("it gave up after %v, want %v to %v", took, tt.least, tt.most)
				}
				if err == nil || !errors.Is(err, errStore) || !strings.HasSuffix(err.Error(), tt.want) {
					t.Errorf("err = %v, want it to end with %q", err, tt.want)
				}
				time.Sleep(time.Minute) // net/http leaves a connection that's being made to end by itself.
			})
		})
	}
}

// TestBucketSaysWhatFailedBefore checks the error of a bucket that refuses
// connections, and then takes one and never answers.
func TestBucketSaysWhatFailedBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		s, _ := (&s3Network{handler: http.HandlerFunc(hanging), dialFault: func() error {
			if time.Since(start) < 15*time.Second {
				return syscall.ECONNREFUSED
			}
			return nil
		}}).open(t, 1, slog.New(slog.DiscardHandler))
		_, err := s.size(t.Context(), "a")
		const want = "looking for a file: using the bucket: it didn't answer in time, and the try before failed: connection refused"
		if took := time.Since(start); err == nil || err.Error() != want || took != 30*time.Second {
			t.Errorf("after %v: %v, want %q after 30s", took, err, want)
		}
	})
}

// TestBucketAnswersLate checks buckets whose first answer comes late, or is
// slow to arrive once it has begun.
func TestBucketAnswersLate(t *testing.T) {
	// slowly sends body in pieces, a second apart.
	slowly := func(w http.ResponseWriter, body string, pieces int) {
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.Header().Set("Last-Modified", "Fri, 01 Jan 2027 00:00:00 GMT")
		_ = http.NewResponseController(w).Flush()
		for i := range pieces {
			time.Sleep(time.Second)
			_, _ = io.WriteString(w, body[i*len(body)/pieces:(i+1)*len(body)/pieces])
			_ = http.NewResponseController(w).Flush()
		}
	}
	list := func(ctx context.Context, s *bucket) error { _, err := s.list(ctx, "."); return err }
	for _, tt := range []struct {
		name  string
		fault func() func(http.ResponseWriter, *http.Request, int) bool
		dial  func() func() error
		do    func(context.Context, *bucket) error
		// least is how long it takes, at the least.
		least time.Duration
	}{
		{name: "20 seconds to begin", do: list, least: 20 * time.Second, fault: func() func(http.ResponseWriter, *http.Request, int) bool {
			return func(http.ResponseWriter, *http.Request, int) bool { time.Sleep(20 * time.Second); return false }
		}},
		{name: "down for 20 seconds", do: list, least: 20 * time.Second, dial: func() func() error {
			start := time.Now()
			return func() error {
				if time.Since(start) < 20*time.Second {
					return syscall.ECONNREFUSED
				}
				return nil
			}
		}},
		{name: "a list that takes 50 seconds", do: list, least: 50 * time.Second, fault: func() func(http.ResponseWriter, *http.Request, int) bool {
			return func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				slowly(w, "<ListBucketResult>"+strings.Repeat(" ", 100)+"</ListBucketResult>", 50)
				return true
			}
		}},
		{name: "a download that takes 75 seconds", least: 75 * time.Second, fault: func() func(http.ResponseWriter, *http.Request, int) bool {
			return func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				slowly(w, strings.Repeat("a", 750), 75)
				return true
			}
		}, do: func(ctx context.Context, s *bucket) error {
			got, err := readAll(ctx, s, "a", 1000)
			if err == nil && len(got) != 750 {
				return fmt.Errorf("read %d bytes", len(got))
			}
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &s3Network{handler: newFakeBucket(false)}
				if tt.fault != nil {
					n.fault = tt.fault()
				}
				if tt.dial != nil {
					n.dialFault = tt.dial()
				}
				s, _ := n.open(t, 1, slog.New(slog.DiscardHandler))
				start := time.Now()
				if err := tt.do(t.Context(), s); err != nil {
					t.Errorf("after %v: %v", time.Since(start), err)
				}
				if took := time.Since(start); took < tt.least {
					t.Errorf("it took %v, want at least %v", took, tt.least)
				}
				if tt.dial == nil && n.made() != 1 {
					t.Errorf("%d requests, want 1", n.made())
				}
			})
		})
	}
}

// TestBucketGoesSilent checks a request that gets 503s for 9 minutes, and then
// no answer, and that the warnings say when it ends.
func TestBucketGoesSilent(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("from its first answer: %t", first), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log, logged := logOf()
				fake := newFakeBucket(false)
				n := &s3Network{handler: fake}
				s, _ := n.open(t, 1, log)
				if !first {
					if _, err := s.list(t.Context(), "."); err != nil {
						t.Fatal(err)
					}
				}
				start := time.Now()
				refuses := until(9*time.Minute, answering503)
				n.fault = func(w http.ResponseWriter, r *http.Request, i int) bool {
					if !refuses(w, r, i) {
						hang(r)
					}
					return true
				}
				_, err := s.list(t.Context(), ".")
				if took := time.Since(start); err == nil || took < 10*time.Minute || took > 11*time.Minute {
					t.Errorf("it gave up after %v with %v, want 10 to 11 minutes", took, err)
				}
				if log := logged.String(); !strings.Contains(log, "for_up_to=10m0s") {
					t.Errorf("no warning has the 10 minutes there are:\n%s", log)
				}
			})
		})
	}
}

// TestBucketSlowUpload checks an upload that takes longer than a request is
// tried for, and goes on moving. It's also tried again if it then fails.
func TestBucketSlowUpload(t *testing.T) {
	for _, failures := range []int{0, 1, 15} {
		t.Run(fmt.Sprintf("%d failures", failures), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log, logged := logOf()
				fake := newFakeBucket(false)
				var puts atomic.Int32
				s, _ := (&s3Network{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPut {
						nth := int(puts.Add(1))
						var body bytes.Buffer
						for nth == 1 { // Only the first is slow.
							n, err := io.CopyN(&body, r.Body, 64<<10)
							if n == 0 || err != nil && err != io.EOF {
								break
							}
							time.Sleep(20 * time.Second)
						}
						_, _ = io.Copy(&body, r.Body)
						if nth <= failures {
							answering503(w, r)
							return
						}
						r.Body = io.NopCloser(&body)
					}
					fake.ServeHTTP(w, r)
				})}).open(t, 1, log)
				if _, err := s.list(t.Context(), "."); err != nil {
					t.Fatal(err)
				}
				const size = 45 * 64 << 10
				start := time.Now()
				err := s.put(t.Context(), "a", bytes.NewReader(make([]byte, size)), size)
				if took := time.Since(start); err != nil || took < 12*time.Minute || int(puts.Load()) != failures+1 {
					t.Errorf("after %v and %d tries: %v, want it to finish after over 12 minutes", took, puts.Load(), err)
				}
				if failures > 0 && !strings.Contains(logged.String(), " for_up_to=") {
					t.Errorf("the warning has no time:\n%s", logged)
				}
			})
		})
	}
}

// TestBucketSaysWhenItStops checks that the warning of a request that only
// minio-go still tries again has no time. The list started again once, and gets
// no further after that.
func TestBucketSaysWhenItStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, logged := logOf()
		var rounds atomic.Int32
		s, _ := (&s3Network{handler: pages(45, 20*time.Second, func(w http.ResponseWriter, r *http.Request, page, asked int) bool {
			if page == 1 {
				rounds.Store(int32(asked)) //nolint:gosec // it's small.
			}
			if rounds.Load() == 1 && page == 44 || rounds.Load() == 2 && page == 35 {
				answering503(w, r)
				return true
			}
			return false
		})}).open(t, 1, log)
		if _, err := s.list(t.Context(), "."); err == nil || rounds.Load() != 2 {
			t.Errorf("err = %v after starting %d times, want it to fail after 2", err, rounds.Load())
		}
		lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], "for_up_to=10m0s") || strings.Contains(lines[1], "for_up_to") {
			t.Errorf("want two warnings, and a time only in the first:\n%s", logged)
		}
	})
}

// pages answers a list of count pages, each after wait. fault may answer a
// page itself, and is given how often that page has been asked for.
func pages(count int, wait time.Duration, fault func(w http.ResponseWriter, r *http.Request, page, asked int) bool) http.Handler {
	var mu sync.Mutex
	asked := map[int]int{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := 1
		_, _ = fmt.Sscanf(r.URL.Query().Get("continuation-token"), "%d", &page)
		mu.Lock()
		asked[page]++
		times := asked[page]
		mu.Unlock()
		if fault != nil && fault(w, r, page, times) {
			return
		}
		time.Sleep(wait)
		_, _ = fmt.Fprintf(w, "<ListBucketResult><Contents><Key>dev/%d</Key></Contents>", page)
		if page < count {
			_, _ = fmt.Fprintf(w, "<IsTruncated>true</IsTruncated><NextContinuationToken>%d</NextContinuationToken>", page+1)
		}
		_, _ = io.WriteString(w, "</ListBucketResult>")
	})
}

// TestBucketLongList checks lists of many pages that take longer in all than a
// request is tried for.
func TestBucketLongList(t *testing.T) {
	const count = 45
	for _, tt := range []struct {
		name  string
		fault func(w http.ResponseWriter, r *http.Request, page, asked int) bool
		// The list fails after least to most, if most is set.
		least, most time.Duration
	}{
		{name: "nothing fails"},
		{name: "a page fails once, late", fault: func(w http.ResponseWriter, r *http.Request, page, asked int) bool {
			if page != count-1 || asked > 1 {
				return false
			}
			answering503(w, r)
			return true
		}},
		// minio-go gives up on the page, so the list starts again.
		{name: "a page fails for a while, late", fault: func(w http.ResponseWriter, r *http.Request, page, asked int) bool {
			if page != count-1 || asked > 10 {
				return false
			}
			answering503(w, r)
			return true
		}},
		// It gets to the page again after 15 minutes, and has no time left then.
		{name: "a page always fails, late", least: 28 * time.Minute, most: 31 * time.Minute, fault: func(w http.ResponseWriter, r *http.Request, page, _ int) bool {
			if page != count-1 {
				return false
			}
			answering503(w, r)
			return true
		}},
		{name: "a page is never answered, late", least: 24 * time.Minute, most: 26 * time.Minute, fault: func(_ http.ResponseWriter, r *http.Request, page, _ int) bool {
			if page != count-1 {
				return false
			}
			hang(r)
			return true
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := (&s3Network{handler: pages(count, 20*time.Second, tt.fault)}).open(t, 1, slog.New(slog.DiscardHandler))
				start := time.Now()
				files, err := s.list(t.Context(), ".")
				took := time.Since(start)
				if tt.most == 0 {
					if err != nil || len(files) != count {
						t.Errorf("after %v it listed %d files, %v; want %d", took, len(files), err, count)
					}
					return
				}
				if err == nil || took < tt.least || took > tt.most {
					t.Errorf("it ended after %v with %v, want it to fail after %v to %v", took, err, tt.least, tt.most)
				}
			})
		})
	}
}

// TestBucketUploadInPartsLimit checks an upload in parts that takes longer in
// all than a request is tried for, and one of which a part never succeeds.
func TestBucketUploadInPartsLimit(t *testing.T) {
	for _, fails := range []bool{false, true} {
		size := int64(192 << 20) // 12 parts.
		if fails {
			size = 40 << 20 // 3 parts, as they're sent many times.
		}
		t.Run(fmt.Sprintf("a part fails: %t", fails), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				aborted := make(chan struct{}, 1000)
				s, _ := (&s3Network{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					query := r.URL.Query()
					_, _ = io.Copy(io.Discard, r.Body)
					switch {
					case r.Method == http.MethodDelete:
						aborted <- struct{}{}
						w.WriteHeader(http.StatusNoContent)
					case r.Method == http.MethodPost && query.Has("uploads"):
						_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>one</UploadId></InitiateMultipartUploadResult>")
					case r.Method == http.MethodPost:
						_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>backups</Bucket><ETag>"x"</ETag></CompleteMultipartUploadResult>`)
					case fails && query.Get("partNumber") == "2":
						answering503(w, r)
					default:
						time.Sleep(55 * time.Second)
						w.Header().Set("ETag", `"x"`)
					}
				})}).open(t, 1, slog.New(slog.DiscardHandler))
				start := time.Now()
				err := s.put(t.Context(), "a", io.NewSectionReader(zeros{}, 0, size), size)
				took := time.Since(start)
				if !fails {
					if err != nil || took < 11*time.Minute {
						t.Errorf("after %v: %v, want it to finish after at least 11 minutes", took, err)
					}
					return
				}
				if err == nil || took < 9*time.Minute || took > 12*time.Minute {
					t.Errorf("it ended after %v with %v, want it to fail after about 10 minutes", took, err)
				}
				if len(aborted) == 0 {
					t.Error("the parts weren't removed")
				}
			})
		})
	}
}

// zeros is an endless file of them.
type zeros struct{}

func (zeros) ReadAt(p []byte, _ int64) (int, error) { clear(p); return len(p), nil }

// TestBucketHostIsLost checks that a host that isn't found is only final until
// the bucket has answered.
func TestBucketHostIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, logged := logOf()
		n := &s3Network{handler: newFakeBucket(false)}
		s, _ := n.open(t, 1, log)
		if _, err := s.list(t.Context(), "."); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Minute) // The connection is closed by then.
		start := time.Now()
		n.dialFault = func() error {
			if time.Since(start) < 5*time.Minute {
				return &net.OpError{Op: "dial", Err: &net.DNSError{Name: "s3.example.com", IsNotFound: true}}
			}
			return nil
		}
		_, err := s.list(t.Context(), ".")
		if took := time.Since(start); err != nil || took < 5*time.Minute {
			t.Errorf("after %v: %v, want it to work after 5 minutes", took, err)
		}
		if !strings.Contains(logged.String(), `err="using the bucket: no such host" for_up_to=10m0s`) {
			t.Errorf("it logged\n%s", logged)
		}
	})
}

// TestBucketSlowAfterStartingAgain checks that a request that moves slowly, and
// then fails, still has its 10 minutes in a later round, if none got past it.
func TestBucketSlowAfterStartingAgain(t *testing.T) {
	const size = 40 << 20 // 3 parts.
	slow := 11 * time.Minute
	upload := func() http.HandlerFunc {
		var starts, parts atomic.Int32
		return func(w http.ResponseWriter, r *http.Request) {
			query := r.URL.Query()
			switch {
			case r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodPost && query.Has("uploads"):
				if starts.Add(1) <= 10 { // All of minio-go's tries.
					answering503(w, r)
					return
				}
				_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>one</UploadId></InitiateMultipartUploadResult>")
			case r.Method == http.MethodPost:
				_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>backups</Bucket><ETag>"x"</ETag></CompleteMultipartUploadResult>`)
			default:
				nth := parts.Add(1)
				for nth == 1 {
					if n, _ := io.CopyN(io.Discard, r.Body, 256<<10); n == 0 {
						break
					}
					time.Sleep(slow / 64)
				}
				_, _ = io.Copy(io.Discard, r.Body)
				if nth <= 15 {
					answering503(w, r)
					return
				}
				w.Header().Set("ETag", `"x"`)
			}
		}
	}
	list := func() http.HandlerFunc {
		return pages(3, 0, func(w http.ResponseWriter, r *http.Request, page, asked int) bool {
			switch {
			case page == 1 && asked <= 10:
				answering503(w, r)
				return true
			case page == 2 && asked == 1: // It's cut short.
				w.Header().Set("Content-Length", "1000")
				for range 22 {
					_, _ = io.WriteString(w, " ")
					_ = http.NewResponseController(w).Flush()
					time.Sleep(slow / 22)
				}
				panic(http.ErrAbortHandler)
			}
			return false
		}).ServeHTTP
	}
	for _, tt := range []struct {
		name    string
		handler func() http.HandlerFunc
		do      func(context.Context, *bucket) error
	}{
		{"a part", upload, func(ctx context.Context, s *bucket) error {
			return s.put(ctx, "a", io.NewSectionReader(zeros{}, 0, size), size)
		}},
		{"a page's answer", list, func(ctx context.Context, s *bucket) error { _, err := s.list(ctx, "."); return err }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := (&s3Network{handler: tt.handler()}).open(t, 1, slog.New(slog.DiscardHandler))
				start := time.Now()
				err := tt.do(t.Context(), s)
				if took := time.Since(start); err != nil || took < 10*time.Minute {
					t.Errorf("after %v: %v, want it to finish after over 10 minutes", took, err)
				}
			})
		})
	}
}
