[![Darn It! Find broken Markdown links and get a tested Git patch. A red 404 Christmas sweater with a very worried reindeer.](web/card.png)](https://darn-it-caxi5.sprites.app/)

# Darn It!

[Try the agent](https://darn-it-caxi5.sprites.app/) · [Watch 28 seconds](https://darn-it-caxi5.sprites.app/demo.mp4) · [See its patch land](https://github.com/kuma0128/darn-it/commit/d9be09b5e6a7a32ea4153f34aff84ff8561edc39)

A personal Markdown repair agent for [Fly.io Hack-mas](https://fly.io/hackmas/). Give it a public GitHub repo. Each broken local link tears a hole in the sweater. Open a hole to see the source line, the evidence and the proposed repair. The agent checks your choices with Git on a disposable copy. You decide whether to apply the patch.

## Try Santa’s manual

Click **Try Santa’s demo**. It compares two real commits, [before](https://github.com/kuma0128/darn-it/tree/c0c162b6c7e209d9fdc3d81b702022149175c72a) and [after](https://github.com/kuma0128/darn-it/tree/969853d1c6469043b9378abd223737fbccb17e59) a reorganization. The tiny Git archives ship with the app so the demo also works during a GitHub outage.

1. **Open hole 1.** The checklist moved. Only one new file has identical contents.
2. **Open hole 2.** “Landing in heavy fog” lost its heading. On our live run, the nearest vector pointed to emergency landing sites. Pinecone’s reranker put the actual instructions first.
3. **Open hole 3.** Two files are named `returns.md`. Read the sentence, choose `toys/returns.md` and click **Mend 3 links**. Toggle **Before** and **After** to see 2/5 become 5/5.
4. **Scan again.** If you left “Remember” checked, the third repair is now selected for this browser. Use **Scan details → Forget choices for this repo** to start fresh.

| Candidate heading for hole 2 | Cosine similarity | Reranker relevance |
| --- | ---: | ---: |
| Emergency landing sites | **0.831** | 0.015 |
| Touchdown in poor visibility | 0.814 | **0.988** |

### Beyond the demo

Choose **How it works → Scan a live example**, or paste a public repo. At [golang/example@7f05d21](https://github.com/golang/example/tree/7f05d217867b2af52b0a28c6d1c91df97e1b5b39), Darn It! found **3 broken destinations among 92**. It fixed a dotted anchor automatically. We checked the two [Formatting Values references](https://github.com/golang/example/blob/7f05d217867b2af52b0a28c6d1c91df97e1b5b39/gotypes/README.md#L2047) against the [TypeString documentation](https://github.com/golang/example/blob/7f05d217867b2af52b0a28c6d1c91df97e1b5b39/gotypes/README.md#L2549) and selected `#formatting-support` for both. The patch applied cleanly in a separate copy and the agent verified 92/92. The upstream repository was untouched. The live example follows HEAD, so its results can change.

## Inside the Sprite

- [Read](archive.go) a bounded GitHub ZIP and pin its commit. [Parse](markdown.go) Markdown with Goldmark, keeping byte offsets for links, images and reference definitions. A repeat visit can compare the last revision seen in this browser.
- [Trace](agent.go) exact moves, capitalization, filenames and anchors first. For unresolved links, [the Pinecone connector](needle.go) embeds public labels and up to 64 candidate headings or paths with `multilingual-e5-large`. The top eight by cosine go to `bge-reranker-v2-m3`. A score of at least 0.60 and a lead of 0.18 are needed to preselect a semantic match. You can reject any suggestion.
- **Remember a decision.** Pinecone stores a label vector with opaque browser/repo, source and destination digests. Retrieval requires the same scope and source, a close label match and a target that still resolves. An uncertain match stays open. The [Sprites gateway](https://docs.fly.io/sprites/sprites-2/connectors) holds the API key outside the VM.
- [Verify](patch.go) only the choices from the stored scan. The agent reparses the edits, checks every tracked destination, generates a unified diff, runs `git apply --check --apply` on fresh copies of the affected files and compares the result byte for byte. It never executes repository code or pushes to GitHub.

## Run locally

With Go 1.27.5 or newer and Git on your path, run the following from the repository root.

```sh
go test ./...
go run .
```

Open [localhost:8080](http://127.0.0.1:8080). Local mode needs no credentials. For the demo, manually choose `flight.md#touchdown-in-poor-visibility` as well as the toy returns desk. Semantic ranking and personal memory require a connected Sprite.

### Run with Pinecone

1. Create a Linux x86-64 Sprite with Git installed. Attach a [Pinecone connector](https://docs.fly.io/sprites/sprites-2/connectors) scoped to that Sprite. Use a dedicated project.
2. Create a [managed index](https://docs.pinecone.io/reference/api/2026-10/control-plane/create_index) named `darn-it` with a dense vector field named `embedding`, dimension 1024, cosine metric. The app uses the `repairs` namespace and API version `2026-10`.
3. Set `ORG` and `SPRITE` to your own names, then build and register the HTTP service.

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o darn-it .
flyctl sprites file push -o "$ORG" -s "$SPRITE" ./darn-it /home/sprite/darn-it
flyctl sprites exec -o "$ORG" -s "$SPRITE" -- chmod 755 /home/sprite/darn-it
flyctl sprites services register -o "$ORG" -s "$SPRITE" http --port 8080 \
  --cwd /home/sprite -- /home/sprite/darn-it -sprite -listen 0.0.0.0:8080
flyctl sprites url -o "$ORG" "$SPRITE"
```

## Scope and privacy

The agent checks local destinations in readable Markdown. It skips external sites and unverified fragments. Heading slugs approximate GitHub’s renderer. A passing check proves the target exists in the snapshot. Review the meaning before applying.

Limits per snapshot are 24 MiB zipped, 30,000 entries and 400 Markdown files of up to 384 KiB each, with 5 MiB of text total. Each pass shows up to 32 holes and uses at most five semantic queries. The sweater maps the first nine holes.

Recent names and commits stay in local storage. The Sprite prunes scan receipts after a day and shared ranking caches after two weeks on subsequent requests. Pinecone receives public link labels, headings and paths for inference. The optional memory cookie lasts 30 days. Forget saved choices before clearing cookies to remove their index records.

The sweater illustrations and original instrumental were generated with OpenAI tools. The video shows the running agent with edited timing, zooms and captions. [DM Sans](web/fonts/OFL-dmsans.txt) and [Fraunces](web/fonts/OFL-fraunces.txt) ship under the SIL Open Font License.
