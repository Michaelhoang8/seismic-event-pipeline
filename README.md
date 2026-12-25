# The ones nobody heard

One week in November, 1,975 earthquakes were put on a list. Nearly all the small ones were in the United States. Is the ground really busier there, or is that just where people are listening?

![A map of the world with a wobbling jelly wherever there was an earthquake. The small ones are all in the United States and the big ones are everywhere else](docs/images/jelly.webp)

**Try it:** download [`jelly/index.html`](jelly/index.html) and open it. It’s one file and works offline.

Each earthquake is a jelly. Play the week, then look at just the small ones and just the big ones.

| | How many | In the United States |
| --- | --- | --- |
| Small, under 2.5 | 1,597 | 99% |
| Medium | 292 | 76% |
| Big, 4.5 and up | 86 | 2% |

Big ones get heard wherever they are. And small ones follow a rule: each step down in size is about ten times as common. So the big ones tell you how many small ones there should have been. For magnitude 3 and up, that’s about 1,752, somewhere between 1,008 and 3,433. The list has 221.

It’s the same with bug reports, potholes or complaints. A map of reports is a map of who’s reporting.

## None got lost

The other half is a Go program that carries those earthquakes from the list to a map, through a messenger that keeps getting killed.

![The map of earthquakes, with a list to pick from](docs/images/map.webp)

- **The messenger was really killed, twice.** 1,749 earthquakes were written down and left waiting. When it came back, every one got through.
- **Nothing counts twice.** It was killed just after passing one on, before ticking it off. It sent it again, and the second copy was spotted.
- **One bad message can’t block the rest.** After three tries it’s put aside, with the original kept, until someone fixes it.
- **You can build the map again from nothing.** A second copy, made from the messages alone, came out exactly the same.

![What happened when the messenger was killed: 1,999 written down, 1,749 waiting, 250 on the map](docs/images/killed.webp)

## Run it

You need Go 1.27.4. Nothing else, and no accounts.

```sh
go build -o seismic ./cmd/seismic
./seismic experiment --evidence .runtime/my-run
./seismic serve --port 8779 --evidence .runtime/my-run
```

Then open http://127.0.0.1:8779. The middle line does all the killing again, for real. To see the run saved here, leave out both `--evidence` parts and skip that line. On Windows, name the program `seismic.exe`.

To work out the missing ones again: `./seismic missed`

<details>
<summary><b>Good to know</b></summary>

- The list is made by American networks, and doesn’t try to have everyone’s small ones. Other countries keep their own.
- One week is a small sample, which is why the range is so wide.
- This doesn’t predict earthquakes, and it isn’t a warning service.
- The list has 1,999 entries in all. The rest are quarry blasts, ice and one with no size.
- The messenger is [NATS JetStream](https://nats.io/) and the notes are kept in SQLite, all on one computer. Killing the program was tried. Cutting the power wasn’t.
- More: [how it’s built](docs/ARCHITECTURE.md), [how to run it](docs/RUNBOOK.md), [where the data’s from](docs/DATA-SOURCES.md).

</details>

## Checking it

```sh
go test ./...
node --test jelly/heard.test.js
python scripts/verify_evidence.py
```

The missing ones are worked out in Go and again in JavaScript. A Python program compares every earthquake that got through with the original list.

Code: [MIT](LICENSE). Earthquakes: U.S. Geological Survey, public domain. Fonts are under the SIL Open Font License.
