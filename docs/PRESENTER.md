# Team 2064 touchscreen presenter

## Run the tour

On the Linux x86-64 front PC, extract `bromeliad-linux-amd64-presenter.tar.gz`, open a terminal in the extracted `bromeliad-presenter` folder and run

```sh
./bromeliad presenter
```

The default browser opens [Robot explorer](http://127.0.0.1:5807/presenter). Leave the terminal running. Use Ctrl+C to stop the service before changing modes. If you are building from source, run `cd web && npm ci && cd ..` and then `make presenter-kit` from the repository root. Use `make presenter` to run on the build computer.

This server listens on the front computer only. It serves the presentation and its local files, with no pit credentials, collector API, robot connection or event network required. Keep the pit crew on their usual `bromeliad pit` instance. For a manual browser launch use `-no-open`. To change the port use `-port 5808`.

## Present at an event

1. Connect the touchscreen's video cable and its upstream USB data cable. Tap a thumbnail to select a mechanism. Tap the team logo to go home. A keyboard can also use the left and right arrows and Home.
2. Pinch or use the magnifiers to zoom, drag to pan, and use the circular arrow to reset. Enlarge the media for a closer look. When a GLB is attached, tap **3D**, drag to rotate and pinch to zoom. The **Video** option appears for a local clip.
3. **Play tour** advances every 12 seconds. Interacting with the media or selecting a page pauses the loop. After 90 seconds of inactivity the tour starts from home unless a video is playing or the operating system requests reduced motion.
4. Use **Onshape** to show a QR code for visitors' phones. The QR code is generated locally. Opening the document requires internet and the appropriate Onshape permissions. The optional new-tab link leaves the local tour, so use the QR code on a locked-down kiosk.

For Chromium kiosk mode, start the service with `./bromeliad presenter -no-open`, then use a second terminal to launch a separate browser profile.

```sh
chromium --kiosk --no-first-run --user-data-dir="$HOME/.local/share/bromeliad-kiosk" http://127.0.0.1:5807/presenter
```

## Prepare a new tour

Copy the example folder once. Keep your own copy separate from future kit updates.

```sh
cp -R presentations/bandit presentations/competition
./bromeliad presenter -edit -dir presentations/competition
```

The [editor](http://127.0.0.1:5807/presenter/edit) lets you change team and season text, add or reorder pages, write descriptions and attach media. The first page is home. Each page needs a title and a PNG, JPEG or WebP. A short headline and two or three sentences work well at arm's length. Up to 32 pages are supported.

Uploads are written into the selected directory immediately under generated names. **Save tour** replaces `tour.json` after checking the file references. **View saved tour** opens the saved version in a separate tab. Reload an already open tour after saving. Removing or replacing a file in the editor keeps the original on disk. Review the folder for unused media before distributing it.

Stop the editor and start the read-only version for visitors.

```sh
./bromeliad presenter -dir presentations/competition
```

Copy that entire folder between machines, including `tour.json`. If editing by hand, use simple filenames with letters, digits, hyphens or underscores and lower-case extensions. Keep files directly beside the JSON.

## Bring in CAD

Use a clear render on each page. This works immediately even when the PC has limited graphics support. Add a model when rotation helps explain a design decision.

1. Select the relevant part or assembly in Onshape. Use [Export](https://cad.onshape.com/help/Content/File/exporting_files.htm) and choose GLB, starting with coarse or medium resolution. Export a single subsystem first. Suppress unnecessary fasteners and internal detail if navigation feels slow.
2. In the editor select the page, choose **3D model**, upload the self-contained GLB and save. Use ordinary uncompressed glTF 2.0 geometry with embedded resources. External files and extra compression decoders such as Draco are unsupported. The viewer needs WebGL 2. A missing or unreadable model falls back to the image.
3. Optional clips can be MP4 or WebM, subject to browser codec support. Clips start muted. The upload limit is 64 MiB per file.
4. For live CAD, paste an approved [Onshape sharing link](https://cad.onshape.com/help/Content/Collaboration/share_documents.htm). A page without a link uses the home page's link. Clear the home link to turn this fallback off. Test from a signed-out phone before showing the code to visitors. Anyone who can scan it can copy the link. Bromeliad never changes sharing permissions or signs in to Onshape.
5. Re-export the GLB or render when CAD changes. These are local snapshots. The live link opens separately.

Before load-in, disconnect internet and walk through every page with the actual touchscreen. Check the corners for touch alignment, play each clip and rotate each model. Then restart the PC and verify that the saved tour opens.

## Included Bandit material

The example uses Team 2064's [2026 robot photo and CAD reference](https://2064.team/robots) and mechanism renders from its [2026 engineering notebook](https://docs.google.com/document/d/1sJ4UnWthWbwBFwkm89uRD-Exee4FkW7oc9Mlz8DmQvg/edit?usp=sharing). The page descriptions summarize the notebook for visitors. The starter folder contains a photograph and seven renders. No Bandit GLB or video is included.
