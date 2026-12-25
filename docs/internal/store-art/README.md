# Store pictures

One set for both stores, in the landing page's look. `render.sh` draws it from the landing's own files: tokens, fonts and paper (`site/paper.css`), felt cats (`site/landing`). When the landing changes, run it again.

- `pictures.mjs`: the seven pictures in order (headline, line, capture, cats) and the feature graphic. The headlines are the landing's.
- `style.css`, `render.mjs`: the layout and each set's size. It stops on a missing font, picture or capture, and on a headline over the edge.
- `captures/`: the real app, showing the made-up computer "workbench" (`client/ui/fixture/store`): `ios`, `phone`, `tablet7`, `tablet10`. `client/ui/fixture/store/StoreShots.test.tsx` fails when a scene names a phone or a store.

Retake the captures after the app's look changes:

```sh
PROOF=$TMPDIR/shots scripts/shots/product-shots.sh appstore   # on a Mac with Xcode; $PROOF/appstore/*.png into captures/ios
PROOF=$TMPDIR/shots scripts/shots/product-shots.sh play       # the lane phone; $PROOF/play/* into captures/
docs/internal/store-art/render.sh
```

App Store: the next version takes `../app-store-listing` by itself (`scripts/app-store-release.py`). Google Play: `android-play-listing.yml`, by hand; its texts are pasted from `../play-listing/listing.md`.
