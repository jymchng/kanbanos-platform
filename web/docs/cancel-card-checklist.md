# Cancel card - manual frontend checklist

There is no web test runner in this repo (CI runs `tsc && vite build`), so the
interactive behaviour is verified by hand:

1. Log in as an admin (`alice` / `password123` on the seeded `acme` tenant),
   open a board with at least one card.
2. Open the card menu (`...` on the card) and choose **Cancel card**: the
   reason dialog opens.
3. Submit with an empty reason, 1-2 characters, and 2001+ characters: the
   confirm button stays disabled and the counter turns red below 3 chars.
4. Enter a valid reason and confirm: the card disappears from the board
   immediately (optimistic), a green toast says "Card #N cancelled", and the
   system comment with the reason appears in the card's comment list.
5. Open the same card in the drawer: a red "Card cancelled" banner shows the
   reason, actor, timestamp and previous state, plus **Restore card**.
6. Click **Restore card**: the banner disappears, the toast confirms, and the
   card is back on the board in its previous column.
7. Cancel again from the drawer's **Cancel card** button and repeat 4-5 to
   check both entry points.
8. Force an error (e.g. log in as a member without the `archive`
   permission): the dialog shows the server's forbidden message and the card
   reappears on the board (optimistic rollback).
