# Delete an expense

Goal: remove from the list an expense recorded by mistake, so that the total is right.

For the user: each expense in the list can now be deleted, and the total adjusts at once.

## Stories

- US-01: As a person who records expenses, I want to delete one, so that the total does not count what I did not spend.

## Constraints

- CON-01: Deleting asks for no confirmation and cannot be undone.
- CON-02: Two expenses may have the same description and the same value. Deleting one does not delete the other.
- CON-03: Expenses recorded before this feature can also be deleted.

## Out of scope

- Bringing back a deleted expense.
- Changing an expense.

## Acceptance criteria

- AC-01 (US-01, functional): Each expense in the list has a button "Apagar". With Pão 7,50 and Leite 5,00, recorded in this order, deleting Pão leaves the list with only "Leite: R$ 5,00" and shows "Total: R$ 5,00". When the app is opened again, it stays like that.
- AC-02 (US-01, functional): Deleting an expense that no longer exists, for example because the page was open in two tabs, answers 422 with the message "este gasto não existe mais", and no other expense changes. This holds even if another expense was recorded or deleted after the page was opened.
