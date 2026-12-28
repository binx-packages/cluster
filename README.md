# cluster

Several [BinX](https://github.com/binx-lang/compiler) servers that work as one team: a job that runs on one of them at a time, locks they all respect, and data they all have. When a server dies, the others go on. There's nothing else to install: no etcd, no Redis, no ZooKeeper.

```sh
binx add github.com/binx-packages/cluster
```

```
import cluster

fn main() -> ! {
  let team = cluster.join("shop", ["10.0.0.1:7400", "10.0.0.2:7400", "10.0.0.3:7400"])

  // Runs on one server; when that one dies, on another.
  team.lead("invoices", send_invoices)

  // One server at a time.
  team.lock("order-17", fn() => charge(17))

  // Every server has it.
  let stock: cluster.SharedMap[String, Int] = team.map("stock")
  stock.set("latte", 100)
  print(stock.get("latte") ?? 0)
}
```

If you know Laravel: `team.lock` is `Cache::lock`, `team.lead` is `onOneServer`, and the shared map is a cache that is never wrong. The difference is that no single machine holds them: with three servers, any one can disappear.

What it does, in short:

- **Leader election**: `lead` keeps a job running, on one server at a time.
- **Locks** with a token that always grows, given back when their server dies.
- **Shared maps** of your own types: `set`, `change`, `add`, values that expire, `watch` and `follow`.
- **Several changes at once**, in any of the maps: all of them, or none.
- **Servers that come and go** while everything runs: `team.add`, `team.remove`.
- **Encrypted**: every message, with a key the servers share. What someone records today stays closed to a quantum computer later (ML-KEM-768).
- **On disk**: what was answered is on the disks of more than half of the servers.
- **Tested by breaking it**: random histories of crashes, cut networks, lost disks, disks that stand still and wrong clocks, which a seed plays again exactly.

A whole program to try on one computer: [examples/cafe.bx](examples/cafe.bx).

## Contents

- [How many servers](#how-many-servers)
- [Starting](#starting)
- [Jobs: `lead`](#jobs-lead)
- [Locks](#locks)
- [Shared maps](#shared-maps)
- [Several changes at once](#several-changes-at-once)
- [Servers that come and go](#servers-that-come-and-go)
- [When most of the servers are lost](#when-most-of-the-servers-are-lost)
- [When it can't answer](#when-it-cant-answer)
- [Settings](#settings)
- [What it isn't for](#what-it-isnt-for)
- [Speed](#speed)
- [Compared with etcd and hashicorp/raft](#compared-with-etcd-and-hashicorpraft)
- [How it works](#how-it-works)
- [Tests](#tests)
- [License](#license)

## How many servers

The team works while **more than half** of its servers are there and reach each other.

| Servers | It needs | So this many may fail |
|---|---|---|
| 1 | 1 | 0 |
| 3 | 2 | 1 |
| 5 | 3 | 2 |

Three is the usual number. Two are no safer than one, and four no safer than three. The most is 60, but each change goes to every server, so more than seven make it slower for nothing.

## Starting

Every server runs the same program, with the same list and the same key:

```sh
openssl rand -hex 32          # once; the output is the key
export CLUSTER_KEY=...        # on every server
```

`join` comes back at once. The first call waits for the others, or `team.ready(ms)` does and says whether they came:

```
let team = cluster.join("shop", ["10.0.0.1:7400", "10.0.0.2:7400", "10.0.0.3:7400"])
if not team.ready(30_000) {
  print("still alone after 30 seconds")
}
```

A server finds itself in the list by its own addresses. When it can't (a load balancer, several servers on one computer), tell it: `CLUSTER_ME=10.0.0.1:7400`.

The very first time, **all** the servers must be there: each writes down who the others are. From then on more than half are enough, also after all of them were stopped.

Alone, on your own computer, `cluster.join("shop", ["127.0.0.1:7400"])` works without a key.

`team.leave()` before the program ends hands its jobs and locks to the others at once. Without it, they wait for the lease (10 seconds).

## Jobs: `lead`

```
team.lead("invoices", send_invoices)
```

Call it on every server: one of them runs `send_invoices`, and the others wait their turn. When that server dies or loses the others, the job is stopped there first and then starts elsewhere. When the job ends or fails, it starts again a second later. It gives a `Process`: `stop()` ends it.

## Locks

```
team.lock("order-17", fn() => charge(17))
```

Waits for the lock, runs the work, and gives the lock back, whatever happens. It fails when the lock isn't free in time (10 seconds; `team.within(500).lock(...)` for another limit).

When a server stands still, is cut off, or waits for its disk for too long, its work is **stopped** before another server gets the lock. One thing nobody can stop is a request that is already on its way to another system. For that, `lock_with` gives a token that is bigger each time the lock changes hands, so the other system can refuse an older one:

```
let receipt = team.lock_with("order-17", fn(token) => charge_once(17, token))
```

## Shared maps

```
let carts: cluster.SharedMap[String, Cart] = team.map("carts")
```

Keys and values are your own types.

| | |
|---|---|
| `get(key) -> V?!` | The value now. Asks the others, so it's never old. |
| `nearby(key) -> V?!` | The value as this server knows it: at once, perhaps a moment old. |
| `has(key) -> Bool!`, `all() -> List[Pair]!` | Is it there; everything, as pairs with `key` and `value`. |
| `set(key, value)`, `remove(key)` | Comes back once more than half of the servers have it on disk. |
| `set_for(key, value, ms)` | Goes by itself after `ms`. |
| `add(key, value) -> Bool!` | Only if there's nothing there. |
| `change(key, fn(old) => new) -> V!` | Changes a value others may be changing too, without losing anyone's change. |
| `watch(fn(key, value) => ...)` | Hears each change from now on, from any server; `none` when it was removed. |
| `follow(fn(key, value) => ...)` | The same, but first with everything that's there already. |

`change` is the one to use for a counter: `stock.change("latte", fn(n) => (n ?? 0) - 1)`. Its function may run more than once, so it should only calculate.

## Several changes at once

They all happen, or none does, in as many maps as you like:

```
let sold = team.together([
  stock.if_is("latte", 5),
  stock.to_set("latte", 4),
  orders.to_set(17, "Ana"),
])
```

`false` means that an `if_...` wasn't true, and nothing changed. The parts are `to_set`, `to_remove`, `if_is` and `if_missing`.

## Servers that come and go

```
team.add("10.0.0.4:7400")
team.remove("10.0.0.2:7400")
```

Call them on any server of the team; everything goes on meanwhile. To replace a server, add the new one first and then remove the old one.

Start the new server's program with the team's key and a list that has its own address and at least one of the others'. It gets all the data, and counts for "more than half" once it has it. `remove` comes back once the others can do without that server. From the first start on, the team remembers its servers itself: the lists of the running ones needn't change.

A server whose **disk was replaced** joins again by itself, as a new one.

`team.status()` shows them: `address`, `reached`, `leads`, `counts`.

## When most of the servers are lost

If more than half are gone for good, with their disks, nobody can decide anything any more: the ones left can't know what the lost ones agreed on. On one of them, with its program stopped, run this once:

```
cluster.team("shop", servers).rescue()
```

It becomes a team of one, with everything it knew. Start it again, and `team.add` lets new servers in. Changes only the lost servers knew are lost, and these must never be started again with their old folders.

## When it can't answer

With too few servers, calls fail; they never guess. The failure is `Unavailable`, and says what's wrong:

```
no answer from the team in time: 1 of its 3 servers are there, and it needs 2; 10.0.0.2:7400: could not connect to 10.0.0.2:7400: connection refused (nothing is listening on that port)
```

A `set` that fails with "the change was sent, and may still happen" is really uncertain: the server doesn't know. Read the value again, or use a change that can be repeated.

## Settings

```
let team = cluster.team("shop", servers).timeout(3_000).lease(5_000).join()
```

| Setting | Usually | |
|---|---|---|
| `me(address)` | found by itself, or `CLUSTER_ME` | Which address in the list is this server's |
| `key(text)` | `CLUSTER_KEY` | 32 characters or more, the same everywhere |
| `folder(path)` | `cluster/shop-<address>`, or `CLUSTER_FOLDER` | Where it keeps what it knows |
| `listen(address)` | its address in the list | When it must listen on another one |
| `timeout(ms)` | 10 seconds | How long a call may take; `team.within(ms)` for some calls |
| `lease(ms)` | 10 seconds | How long a server may be silent before its locks go to others. The same on every server |
| `beat(ms)` | 100 ms | A leader that is silent for 10 to 20 beats is replaced. More for servers far apart |
| `silence(ms)` | 3 seconds | How long to wait for another server before connecting again |
| `rest(ms)` | 1 second | The pause before a `lead` job starts again |
| `snapshot_after(n)` | 10,000 | Changes kept one by one before they're written as one |
| `max_message(bytes)` | 256 MB | The biggest message between servers |
| `on_trouble(fn(text) => ...)` | prints it | Trouble nobody asked about, like a job that failed |

## What it isn't for

- **Big data.** Every server keeps all of it in memory. It's for what servers must agree on (stock, settings, who does what), not for your orders table.
- **More speed by more servers.** Each change goes to all of them.
- **A clock.** Locks trust that a clock runs at about the right *speed* (a quarter of the lease is kept as a margin); what time it shows doesn't matter.
- **A server that lies.** Whoever has the key is trusted.

## Speed

Three servers as three parts of one program, on an Apple M1 with one disk, against etcd 3.7.5 built into a Go program the same way. The middle one of three runs, in operations a second; the programs are in [bench/](bench).

| Called on | | cluster | etcd |
|---|---|---|---|
| the leader | `set`, one after another | 75 | 71 |
| | `set`, 100 at once | 3,147 | 2,387 |
| | `get`, 100 at once | 370,370 | 75,756 |
| | `nearby`, 100 at once | 1,470,588 | 101,661 |
| | `lock`, 100 at once | 2,141 | 1,206 |
| another server | `set`, one after another | 72 | 75 |
| | `set`, 100 at once | 2,411 | 1,793 |
| | `get`, 100 at once | 253,164 | 67,949 |
| | `nearby`, 100 at once | 1,449,275 | 102,473 |
| | `lock`, 100 at once | 2,894 | 884 |

The whole run took 5.3 seconds of processor time and 27 MB of memory with cluster, 20.9 seconds and 102 MB with etcd, although cluster made five times as many `nearby` reads.

What to know about these numbers: etcd was called through its own client, as programs do, which costs a trip over the network inside the computer, while cluster is part of the program. Its messages weren't encrypted, cluster's were. And a single `set` is the disk's speed: here three servers share one disk, and each waits about 4.5 ms until it has really written. With a disk each, both are faster.

## Compared with etcd and hashicorp/raft

| | cluster | etcd | hashicorp/raft |
|---|---|---|---|
| What it is | a package in your program | a server of its own, with clients | a Go library |
| Leader election, locks with tokens | yes | yes | election only |
| Shared data | maps of your types | keys and values as bytes | you write it |
| Compare and change, several at once, values that expire, watching | yes | yes | you write it |
| Reads that are never old | yes | yes | you write it |
| Add and remove servers, new ones listen first | yes, one call | yes, by steps | yes, by steps |
| Encrypted | always, by one key | TLS certificates | you provide it |
| Reading old versions, users and permissions | no | yes | no |
| Years of use in production | none yet | many | many |

The last line matters: this package is new.

## How it works

One leader puts every change in a list, and a change counts once more than half of the servers have it on disk. That's the [Raft](https://raft.github.io) algorithm, with the parts its thesis adds: asking before standing for election, reads without writing, snapshots, handing over the lead, and one server at a time in or out.

The code is in small parts: `team/agree.bx` (which changes count, without disk, network or clock, so it can be tested alone), `team/store.bx` (the disk), `team/state.bx` (what the changes mean), `network/link.bx` (the network), `team/engine.bx` (the one process that owns them) and `cluster.bx` (what you call).

A server's folder has a random name inside. A server that comes back with an empty folder is treated as a new one, because it may have forgotten a vote.

## Tests

`./test.sh` runs every line, then 40 random histories: servers crash, are cut off, lose their disks, join and leave, and in each of them no lock may have two holders and nothing that was answered may be lost. They run twice, once inside one test and once as whole programs on simulated machines with wrong clocks and disks that stand still for up to 25 seconds. A history that fails names its seed, and `binx test --seed 17 tests/engine_test.bx` plays it again exactly.

## License

Apache-2.0, see [LICENSE](LICENSE). How to help: [CONTRIBUTING.md](CONTRIBUTING.md).
