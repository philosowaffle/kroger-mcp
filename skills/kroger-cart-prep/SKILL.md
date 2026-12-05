---
name: kroger-cart-prep
description: Fill a shopper's Kroger-family cart (Kroger, King Soopers, Ralphs, Fred Meyer and others) from a grocery list with this server's tools. Covers linking the account, choosing the store, matching each list item on size, price, promo and stock, quantities, and the add-only cart, which ends with a filled cart for the shopper to review and check out themselves.
---

# Prepare a Kroger cart from a list

Use this when a shopper asks you to shop a grocery list, fill or build their cart, or
add items at a Kroger-family store.

## What the API can and can't do

Kroger's public API can **add** to a cart and nothing more. It can't read the cart,
change or remove an item, see past orders, or check out. So:

- The job ends with a filled cart. The shopper reviews it and checks out on the store's
  website or app. Never say an order was placed.
- An add can't be undone from here, only by the shopper on the store's site. Be sure
  before adding: ask when a match is unclear, and add each item once.
- You can't tell what's already in the cart. If the shopper may have added items
  themselves, ask before adding the same thing again.

## 1. Set up

1. `kroger_auth_status` shows whether an account is linked and which store is the
   default. If it isn't linked, call `kroger_login`. The client shows the sign-in link
   when it can; otherwise pass on the `url` it returns. Wait for the shopper to say
   they've finished before adding anything.
2. Price, stock and aisle are per store, so settle the store first. Confirm the default
   with the shopper, or find theirs with `search_locations` (zip code, chain) and save it
   with `set_preferred_location`.
3. Ask, if it matters and you don't know, whether this is for pickup or delivery
   (`add_to_cart` takes `PICKUP` or `DELIVERY`).

If the shopper's own preferences or a saved list are available from another tool, read
them first and use them: brands they always buy, sizes, items to avoid.

## 2. Match each list item

For each line ("2% milk, 1 gallon"):

1. If the shopper gave an exact product (a UPC or product id), look it up with
   `search_products` `product_ids` and use it.
2. Otherwise `search_products` with a plain `term`, at their store, and the
   `fulfillment` they're using so unavailable items drop out. Add `brand` when they
   named one.
3. Compare the candidates on what the list asked for: size or count, price per unit,
   promo price, and stock level. Prefer an in-stock match of the exact size and brand
   asked for; then the cheaper one per unit.
4. If nothing matches closely (wrong size, a different brand, out of stock), pick the
   nearest and mark it as a **substitution**, or ask when the choice is a matter of
   taste. Don't silently swap.
5. `get_product` gives fuller detail for one product (it's cached for a few minutes
   after a search, so it's cheap).

## 3. Quantities

- Add what the list asks for: "3 lemons" is quantity 3, "milk" is 1.
- Watch pack sizes: if the list says "12 eggs" and the product is an 18-pack, or "6
  yogurts" comes as a 4-pack, say how the count changes and ask when it's not obvious.
- Weighed items (produce, deli) may be sold by the pound or each; say which you chose.

## 4. Confirm and add

Show the shopper the matched list (item, size, price, any substitution) before adding,
unless they've told you to go ahead without checking. Then call `add_to_cart` once with
all the UPCs and quantities. Don't repeat a call that succeeded: it would add them
again. If Kroger reports the quota is used up, stop and say so.

## 5. Wrap up

Tell the shopper:

- what was added (and the rough total from the prices you saw, noting it's an estimate),
- what was substituted, and for what,
- what couldn't be matched or was out of stock,

and that the cart is ready to review and check out on the store's website or app.
