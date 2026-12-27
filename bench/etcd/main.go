package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
	"go.etcd.io/etcd/server/v3/embed"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func show(what string, n int, at time.Time) {
	d := time.Since(at)
	fmt.Printf("%s: %d a second (%d ms for %d)\n", what, int(float64(n)/d.Seconds()), d.Milliseconds(), n)
}

func all(k int, f func(w int)) {
	var g sync.WaitGroup
	for w := 0; w < k; w++ {
		g.Add(1)
		go func() { defer g.Done(); f(w) }()
	}
	g.Wait()
}

func main() {
	base, err := os.MkdirTemp("", "etcdbench")
	must(err)
	defer os.RemoveAll(base)
	var first []string
	for i := 0; i < 3; i++ {
		first = append(first, fmt.Sprintf("s%d=http://127.0.0.1:%d", i, 27481+i))
	}
	var es []*embed.Etcd
	for i := 0; i < 3; i++ {
		c := embed.NewConfig()
		c.Name = fmt.Sprintf("s%d", i)
		c.Dir = fmt.Sprintf("%s/%d", base, i)
		c.LogLevel = "error"
		p, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", 27481+i))
		q, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", 27491+i))
		c.ListenPeerUrls, c.AdvertisePeerUrls = []url.URL{*p}, []url.URL{*p}
		c.ListenClientUrls, c.AdvertiseClientUrls = []url.URL{*q}, []url.URL{*q}
		c.InitialCluster = strings.Join(first, ",")
		e, err := embed.StartEtcd(c)
		must(err)
		es = append(es, e)
	}
	lead := 0
	for i, e := range es {
		<-e.Server.ReadyNotify()
		if e.Server.Leader() == e.Server.MemberID() {
			lead = i
		}
	}
	ctx := context.Background()
	for _, who := range []int{lead, (lead + 1) % 3} {
		name := "other"
		if who == lead {
			name = "leader"
		}
		c, err := clientv3.New(clientv3.Config{Endpoints: []string{fmt.Sprintf("127.0.0.1:%d", 27491+who)}})
		must(err)
		put := func(w, n int) {
			for i := 0; i < n; i++ {
				_, err := c.Put(ctx, fmt.Sprintf("k%d-%d", w, i%100), fmt.Sprint(i))
				must(err)
			}
		}
		at := time.Now()
		put(0, 200)
		show(name+": set, one at a time", 200, at)
		at = time.Now()
		all(100, func(w int) { put(w, 200) })
		show(name+": set, 100 at once", 20000, at)
		for _, near := range []bool{false, true} {
			at = time.Now()
			all(100, func(w int) {
				for i := 0; i < 200; i++ {
					var o []clientv3.OpOption
					if near {
						o = append(o, clientv3.WithSerializable())
					}
					_, err := c.Get(ctx, fmt.Sprintf("k0-%d", i%100), o...)
					must(err)
				}
			})
			what := ": get, 100 at once"
			if near {
				what = ": nearby, 100 at once"
			}
			show(name+what, 20000, at)
		}
		s, err := concurrency.NewSession(c)
		must(err)
		at = time.Now()
		all(100, func(w int) {
			for i := 0; i < 20; i++ {
				m := concurrency.NewMutex(s, fmt.Sprintf("/l%d", w))
				must(m.Lock(ctx))
				must(m.Unlock(ctx))
			}
		})
		show(name+": lock, 100 at once", 2000, at)
	}
	var r syscall.Rusage
	syscall.Getrusage(0, &r)
	fmt.Printf("memory at most %d MB, CPU %.1f s\n", r.Maxrss>>20, float64(r.Utime.Sec+r.Stime.Sec)+float64(r.Utime.Usec+r.Stime.Usec)/1e6)
}
