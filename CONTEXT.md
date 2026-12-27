# Ink Machine

A picture frame built around an e-paper panel that rotates through a collection of photos, slowly and without a backlight.

## Hardware

Raspberry Pi zero W. ssh pi@192.168.1.74

## Language

**Frame**:
The whole physical device: panel, computer and the software that drives them.
_Avoid_: Display, device, screen

**Image**:
A source photo as someone supplied it, before any processing.
_Avoid_: Photo, picture, original

**Slide**:
A display-ready version of an Image, sized and toned for the panel.
_Avoid_: Frame (reserved for the device), processed image, render

**Slideshow**:
The ordered rotation of Slides shown on the Frame, shuffled so every Slide appears once before any repeats.
_Avoid_: Playlist, carousel, gallery

**Refresh**:
One physical update of the panel. A _full_ Refresh redraws and clears the whole panel; a _partial_ Refresh updates only part of it.
_Avoid_: Redraw, update, flip

**Tag**:
An Image's location written onto its Slide when it is shown. Typed on the upload page or looked up from the Image's GPS position. Its style (position, font, size, padding) is the Frame's, unless the Image has a style of its own.
_Avoid_: Caption, label

**Dashboard**:
A Home Assistant dashboard, fetched as a picture from a screenshot add-on and shown instead of the Slideshow while switched on.
_Avoid_: Home screen, status page

**Interlude**:
A page the Frame draws itself, the Forecast or the Radar, shown in place of a Slide after every few Slides and staying up as long as one. Interludes that are on follow each other in a round.
_Avoid_: Weather slide, intermission, widget

**Forecast**:
The Interlude with the weather at the Place: now, hour by hour for two days, and day by day for a week.
_Avoid_: Weather report

**Radar**:
The Interlude with a map of where it rained or snowed around the Place in the last few minutes.
_Avoid_: Rain map, precipitation map

**Place**:
Where the Forecast and the Radar are for, looked up by name, with the height the Forecast is for.
_Avoid_: Location (an Image's, as its Tag shows)
