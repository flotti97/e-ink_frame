# Interludes are drawn on the Frame, from open weather data

The Forecast and the Radar could have come from a Home Assistant screenshot, like the Dashboard, or from a weather service's ready-made pictures. Instead the Frame fetches the data and draws both pages in Go (`forecast`, `radar`, on `canvas`), in shapes and the few grays that read well on the panel.

- Screenshots need a Home Assistant add-on to render a browser page, and colour weather cards lose their meaning in 16 grays. Drawn pages need nothing but the Frame and the internet.
- Unlike rendering a Slide (ADR 0001), drawing vector shapes and text is cheap: on the Pi Zero the Forecast takes about 1.5 s and 20 MB, the Radar about 8 s, mostly downloading, and 50 MB.
- Windy, the obvious radar source, offers no static pictures: only a JavaScript map, at €990 a year for production use. RainViewer's free API serves radar tiles for personal use; since 2026 only past frames, up to zoom 7, in one colour scheme. Its colours are mapped back to reflectivity with its published colour table and drawn as grays, with stripes for snow.
- The forecast comes from Open-Meteo (free, no key), which also gives snow depth and the freezing level, and looks places up by name.
- The map under the Radar is Natural Earth (public domain), simplified and embedded (`radar/basemap.bin.gz`, about 2 MB, made by `cmd/basemap`), so it needs no map tile server and its lines stay crisp black.

A failed fetch is tried once more; if it fails again, a Slide is shown instead and the error logged, so the Frame never sits on a stale page waiting for a service.
