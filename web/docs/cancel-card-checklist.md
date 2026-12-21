# Cancel / reopen card - manual frontend checklist

`npm test` (vitest) covers the pure board-filter and saved-view round-trip
logic. The interactive behaviour is verified by hand:

1. Log in as an admin (`alice` / `password123` on the seeded `acme` tenant),
   open a board with at least one card.
2. Open the card menu (`...` on the card) and choose **Cancel card**: the
   reason dialog opens.
3. Submit with an empty reason, 1-2 characters, and 2001+ characters: the
   confirm button stays disabled and the counter turns red below 3 chars.
4. Enter a valid reason and confirm: a green toast says "Card #N cancelled",
   the card stays on the board with a red cancelled treatment (or moves to a
   configured cancelled column), and the system comment with the reason
   appears in the card's comment list.
5. Open the same card in the drawer: a red "Card cancelled" banner shows the
   reason, actor, timestamp and previous state, plus **Reopen card**.
6. Click **Reopen card**: a note dialog opens. Empty/1-2 char/2001+ notes keep
   the confirm button disabled. Submit a note: the banner disappears, the
   toast confirms, the card is active again, and the drawer activity tab shows
   the reopen entry with the old reason in its note.
7. Open **Filters**: the **Status** group has **Active only** and
   **Cancelled**. Cancelled shows only red cards, Active only hides them, and
   clicking an active chip again clears it.
8. With a cancelled filter active, save the view from the Views menu as
   "Cancelled cards", reload the page (or reopen
   `?view=<view-id>`): the view is listed and applying it restores the
   cancelled filter. Copying the link keeps `cancelled=only|active` in the URL.
9. Force an error (e.g. log in as a member without the `archive`/`restore`
   permissions): the dialog shows the server's forbidden message and the
   board rolls the optimistic change back.
