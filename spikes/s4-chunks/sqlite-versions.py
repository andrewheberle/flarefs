#!/usr/bin/env python3
"""Spike S4's database stand-in (#75): writes saved versions of a SQLite
database, as a single-user accounting file changes over a day's work.

It builds an invoicing database of about --size-mib, copies it to v00.db, then
for each of --rounds rounds adds invoices, edits lines and customers, deletes
a few invoices, commits, and copies the file to the next vNN.db. SQLite
updates its fixed-size pages in place, as many single-user databases do, so
`s4 dedup` over the copies shows what each save would upload.

With --pattern recent, the default, edits go to the newest 2% of invoices
and lines, as a day's work mostly does; with --pattern scattered, they land
anywhere in the file, the worst case.

Usage: python3 sqlite-versions.py <out dir> [--size-mib 300] [--rounds 8]
       [--pattern recent|scattered]
"""

import argparse
import os
import random
import shutil
import sqlite3

WORDS = (
    "account adjust annual balance bank bill budget cash charge client contract "
    "cost credit customer debit deposit discount due estimate expense fee freight "
    "goods hours install invoice item labour licence maintenance material order "
    "paid parts payment period price project quote rate receipt refund rent "
    "repair retainer service shipping site supply support tax total travel unit"
).split()


def text(r, n):
    return " ".join(r.choice(WORDS) for _ in range(n))


def add_invoice(c, r, customers):
    cur = c.execute(
        "INSERT INTO invoices (customer_id, issued, notes) VALUES (?, ?, ?)",
        (r.randint(1, customers), f"2026-{r.randint(1, 12):02d}-{r.randint(1, 28):02d}", text(r, 12)),
    )
    for _ in range(r.randint(2, 8)):
        c.execute(
            "INSERT INTO lines (invoice_id, item, qty, price, description) VALUES (?, ?, ?, ?, ?)",
            (cur.lastrowid, text(r, 2), r.randint(1, 20), round(r.uniform(5, 900), 2), text(r, 20)),
        )


def main():
    p = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    p.add_argument("out")
    p.add_argument("--size-mib", type=int, default=300)
    p.add_argument("--rounds", type=int, default=8)
    p.add_argument("--pattern", choices=("recent", "scattered"), default="recent")
    a = p.parse_args()
    os.makedirs(a.out, exist_ok=True)
    db = os.path.join(a.out, "work.db")
    if os.path.exists(db):
        os.remove(db)
    r = random.Random(4)
    c = sqlite3.connect(db)
    c.execute("PRAGMA page_size = 4096")
    c.execute("PRAGMA journal_mode = DELETE")
    c.executescript(
        """
        CREATE TABLE customers (id INTEGER PRIMARY KEY, name TEXT, address TEXT, notes TEXT);
        CREATE TABLE invoices (id INTEGER PRIMARY KEY, customer_id INTEGER, issued TEXT, notes TEXT);
        CREATE TABLE lines (id INTEGER PRIMARY KEY, invoice_id INTEGER, item TEXT, qty INTEGER,
                            price REAL, description TEXT);
        CREATE INDEX invoices_customer ON invoices (customer_id);
        CREATE INDEX lines_invoice ON lines (invoice_id);
        """
    )
    customers = 5000
    for i in range(customers):
        c.execute("INSERT INTO customers (name, address, notes) VALUES (?, ?, ?)",
                  (text(r, 3), f"{r.randint(1, 999)} {text(r, 2)} St", text(r, 30)))
    while os.path.getsize(db) < a.size_mib << 20:
        for _ in range(2000):
            add_invoice(c, r, customers)
        c.commit()
    shutil.copyfile(db, os.path.join(a.out, "v00.db"))

    def pick(top):
        low = 1 if a.pattern == "scattered" else max(1, top - top // 50)
        return r.randint(low, top)

    for v in range(1, a.rounds + 1):
        top = c.execute("SELECT max(id) FROM invoices").fetchone()[0]
        lines = c.execute("SELECT max(id) FROM lines").fetchone()[0]
        for _ in range(200):
            add_invoice(c, r, customers)
        for _ in range(300):
            c.execute("UPDATE lines SET qty = ?, price = ? WHERE id = ?",
                      (r.randint(1, 20), round(r.uniform(5, 900), 2), pick(lines)))
        for _ in range(50):
            c.execute("UPDATE customers SET notes = ? WHERE id = ?", (text(r, 30), r.randint(1, customers)))
        for _ in range(20):
            gone = pick(top)
            c.execute("DELETE FROM lines WHERE invoice_id = ?", (gone,))
            c.execute("DELETE FROM invoices WHERE id = ?", (gone,))
        c.commit()
        shutil.copyfile(db, os.path.join(a.out, f"v{v:02d}.db"))
    c.close()
    os.remove(db)
    print(f"wrote v00.db to v{a.rounds:02d}.db in {a.out}, {os.path.getsize(os.path.join(a.out, 'v00.db')) >> 20} MiB each")


if __name__ == "__main__":
    main()
