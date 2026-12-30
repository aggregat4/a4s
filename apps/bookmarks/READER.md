# Reading articles in Bookmarks

Bookmarks marked as "read later" can be read in Bookmarks itself, on a phone,
a tablet or a computer. It keeps the place in each article, and which ones are
read. This is the design and the plan; the README describes the result.

## Decisions

- **The text is kept until its bookmark is deleted.** `BOOKMARKS_FEED_MONTHS`
  only limits the feed.
- **The feed is the list of unread articles.** Marking an article as read takes
  it out of the feed.
- **An article is read when the user says so**, not when they reach its end.
- **Images are stored in the database**, so an article stays complete when its
  site changes, and the site does not see who reads it. The stored text keeps
  the original addresses, which the feed needs: feed readers cannot sign in.
  The article page replaces them.
- **A place is an offset into the text**, in UTF-16 units as browsers count
  them. The stored text never changes, so the place is the same on every screen
  and at every font size. It is the start of a paragraph.
- **Only the pages of articles and PDFs run scripts**, for keeping the place and
  showing PDFs. Everything else works without them.
- **Reading offline is not included.** It needs a service worker and a way to
  merge places. Nothing here stands in its way: articles have fixed addresses
  and their images come from Bookmarks.

## Keeping the place

- A marker shows the paragraph that is saved as the place.
- The place follows the reader once a paragraph has stayed at reading height, a
  quarter down the screen, for a moment. Scrolling past does not move it.
- Looking back a little does not move it either, as long as the place is still
  on the screen.
- Far away from the place, for example after following a link to a footnote,
  it stays, and a button leads back. It moves if the reader goes on reading
  there for a few paragraphs.
- Clicking or tapping a paragraph makes it the place. `j` and `k` move the place
  to the next and the previous paragraph.
- A tap far away from the place can be undone, because it may have been a
  mistake. One that only ends a selection does not count.
- The server gets each new place at once. A page that comes back to the front
  asks for the place, which another device may have moved.

## PDFs

- **The original file is stored and shown with PDF.js.** Converting PDFs to text
  makes mistakes in formulas, tables and scans that a reader may not notice. The
  viewers of browsers do not tell a page where the reader is.
- **A place is a page and how far down it is**, in thousandths of a page, so it
  is the same on every screen and at every zoom. Only the browser knows how many
  pages there are, and tells the server when it first opens the PDF.
- The place moves by the same rules as in an article, except that it is not a
  paragraph: it follows once the pages have not moved for half a second, or as
  soon as the reader taps them or leaves. There is no marker, so the page number
  in the bar has to be the one that is saved.
- Scrolling far away moves the place too, and a button takes that back.
- After following a link far away, the place stays until the reader has stopped
  there three times, and the button leads back.
- The file is always sent as a download. PDF.js has a worker, which may compile
  WebAssembly to decode some images, and pages may not.

## Stages

1. Fix what stands in the way: articles expire after six months, old bookmarks
   that are marked are never downloaded, and articles whose "read later" was
   taken back stay in the feed.
2. Store the images of articles.
3. Add the reading list and the article page, and mark articles as read or
   unread.
4. Keep the place, with browser tests.
5. Make the other pages fit phones and tablets.
