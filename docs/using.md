# Using Moneyer

## Sets

**New set** makes the set and all its pieces from one form.

1. Under **Start from**, choose a template, such as **Maundy set (4d, 3d, 2d, 1d)**, one of your own sets to copy, or **Empty**.
2. Fill in what the pieces share once: country, ruler, year, material.
3. Correct, add or remove pieces. Anything you leave empty on a piece comes from the set.
4. Record one price for the set, or a price for each piece.

For a 1671 Maundy set that means choosing the template, typing the ruler and the year, and saving. Leave the name empty and the set is called "Maundy set 1671".

Change the year on the set and every piece follows, except a piece with a year of its own. A piece can be moved to another set or out of one from its own page. **Keep the pieces, remove the set** does what it says. In the tray a set shows as one entry; **Settings**, **Collection** changes that.

**Look up** beside a piece fills it in from Numista. Tick **Add Numista's photographs** for pieces you have not photographed.

## The webcam

**Identify a coin** needs a Claude API key; matches with catalogue details need a Numista key too ([keys and costs](settings.md#api-keys-and-what-they-cost)).

1. Hold the coin by its edge, facing the camera, against a plain background.
2. Moneyer says where to move it, and warns about glare, poor light and blur.
3. When the coin is still and sharp it takes the photograph. Press Space to take it yourself.
4. Turn the coin over. It waits for the other face. **Read this face only** skips it.
5. It reads out the matches, most likely first. Choose one, check the form and save.

Nothing is saved until you do. When Moneyer cannot read a date or a mint it leaves the field empty.

The guidance is spoken by the browser, and is also sent to a screen reader when **Speak** is off, so that the two do not talk over each other. Speaking speed, sounds, automatic capture, mirroring and how long to hold still are under **Settings**, **Camera**.

Tips:

- Light from the side shows worn detail. Light from behind the camera causes glare.
- Fingers over the rim can stop the coin being found.
- Coins that share a design at several sizes, such as sovereigns and five-pound pieces, look the same to a camera. Check the denomination.
- In a trial with 20 museum pieces, cropped and softened to look like a webcam's picture, the right type was in the list for all 20 and first for 18. The two others were the right design with the wrong denomination or period. Those were fine coins in good light, so expect less from worn ones held in the hand.
- **Use photographs instead** takes files, from a phone for example.

## Search

Every word you type has to appear somewhere in the coin's text, in any field: `charles silver maundy`. The filters beside the list narrow it by status, country, ruler and so on, by years, by tags, and by whether a coin is in a set or has a photograph. Choose which filters appear under **Settings**, **Collection**.

**Save this search as**, under the filters, keeps a search and its filters. **Print** makes a list of what is shown.

## Import

Under **Import and export**, choose a file and **Look inside**. Moneyer lists what it found and changes nothing until you confirm.

- **OpenNumismat** (`.db`): coins, photographs, tags, prices and buying and selling. Custom fields go in the notes. Coins that look like a set, such as those sharing a series and year, are offered as sets. Work from a copy of the file if OpenNumismat has it open. Tested with file formats 9 and 10.
- **Moneyer backup** (`.zip`)
- **CSV** with a header row

Importing the same file again skips the coins that are already there. One file can hold up to 200,000 coins, and 64 MB of text apart from its photographs. Photographs can have up to 64 megapixels.

## Export

- **Moneyer backup**: everything, with photographs, as JSON and picture files in a ZIP
- **OpenNumismat**: opens in OpenNumismat. It has no sets, so each becomes a tag
- **CSV**

People a collection is shared with get prices, storage and provenance only if they may see them.

## Sharing

**Share and rename** on a collection shares it with a person or a group, to look or to change. Prices, storage and provenance stay hidden from people who can only look, unless you tick the box. Anyone who may change the collection sees everything.

## Keyboard

| Key | |
|-----|---|
| `/` | Search |
| `g` | Collection |
| `a` | Add a coin |
| `s` | New set |
| `c` | Camera |
| `e` | Edit |
| `j`, `k` | Next, previous coin |
| `v` | Tray or table |
| `+`, `-`, `0` | Zoom a photograph in, out, back |
| `?` | List of shortcuts |

Change them, or turn them all off, under **Settings**, **Keyboard**.
