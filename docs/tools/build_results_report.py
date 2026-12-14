"""Render the process report and application schema into results/REPORT.pdf.

Usage: python3 docs/tools/build_results_report.py
Needs only the Python standard library plus cairo (pycairo).
"""
from __future__ import annotations

import pathlib
import textwrap

import cairo

ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = ROOT / "results" / "REPORT.pdf"
SCHEMA_SQL = ROOT / "results" / "schema.sql"

PAGE_W, PAGE_H = 595.28, 841.89
LEFT, RIGHT, TOP, BOTTOM = 46, 46, 48, 46
CONTENT_W = PAGE_W - LEFT - RIGHT

NAVY = (0.17, 0.34, 0.59)
GREEN = (0.12, 0.44, 0.27)
INK = (0.13, 0.13, 0.13)
MUTED = (0.40, 0.40, 0.40)
RULE = (0.78, 0.81, 0.86)
HEAD_BG = (0.93, 0.95, 0.98)
CODE_BG = (0.96, 0.96, 0.97)
ROW_ALT = (0.975, 0.978, 0.984)


class Report:
    def __init__(self, path: pathlib.Path):
        self.surface = cairo.PDFSurface(str(path), PAGE_W, PAGE_H)
        self.ctx = cairo.Context(self.surface)
        self.page = 0
        self.y = TOP
        self._new_page()

    def _new_page(self):
        if self.page:
            self._footer()
            self.surface.show_page()
        self.page += 1
        self.y = TOP
        self.ctx.set_source_rgb(*NAVY)
        self.ctx.rectangle(0, 0, PAGE_W, 8)
        self.ctx.fill()

    def _footer(self):
        self.ctx.set_source_rgb(*MUTED)
        self.ctx.select_font_face("DejaVu Sans", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_NORMAL)
        self.ctx.set_font_size(8)
        label = f"RoachBank process report  ·  page {self.page}"
        ext = self.ctx.text_extents(label)
        self.ctx.move_to((PAGE_W - ext.width) / 2, PAGE_H - 24)
        self.ctx.show_text(label)
        self.ctx.set_source_rgb(*RULE)
        self.ctx.set_line_width(0.6)
        self.ctx.move_to(LEFT, PAGE_H - 34)
        self.ctx.line_to(PAGE_W - RIGHT, PAGE_H - 34)
        self.ctx.stroke()

    def ensure(self, height: float):
        if self.y + height > PAGE_H - BOTTOM:
            self._new_page()

    def spacer(self, h: float = 8):
        self.y += h

    def h1(self, text: str):
        self.ensure(36)
        self.ctx.select_font_face("DejaVu Sans", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_BOLD)
        self.ctx.set_font_size(18)
        self.ctx.set_source_rgb(*NAVY)
        self.ctx.move_to(LEFT, self.y + 16)
        self.ctx.show_text(text)
        self.y += 26

    def h2(self, text: str):
        self.ensure(42)
        self.y += 10
        self.ctx.select_font_face("DejaVu Sans", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_BOLD)
        self.ctx.set_font_size(13)
        self.ctx.set_source_rgb(*NAVY)
        self.ctx.move_to(LEFT, self.y + 12)
        self.ctx.show_text(text)
        self.y += 16
        self.ctx.set_source_rgb(*NAVY)
        self.ctx.set_line_width(1.1)
        self.ctx.move_to(LEFT, self.y)
        self.ctx.line_to(PAGE_W - RIGHT, self.y)
        self.ctx.stroke()
        self.y += 10

    def h3(self, text: str):
        self.ensure(28)
        self.y += 6
        self.ctx.select_font_face("DejaVu Sans", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_BOLD)
        self.ctx.set_font_size(11)
        self.ctx.set_source_rgb(*GREEN)
        self.ctx.move_to(LEFT, self.y + 10)
        self.ctx.show_text(text)
        self.y += 18

    def _wrap(self, text: str, width: float, size: float, bold=False, mono=False, italic=False):
        face = "DejaVu Sans Mono" if mono else "DejaVu Sans"
        slant = cairo.FONT_SLANT_ITALIC if italic else cairo.FONT_SLANT_NORMAL
        weight = cairo.FONT_WEIGHT_BOLD if bold else cairo.FONT_WEIGHT_NORMAL
        self.ctx.select_font_face(face, slant, weight)
        self.ctx.set_font_size(size)
        words = text.split()
        if not words:
            return [""]
        lines, cur = [], words[0]
        for word in words[1:]:
            trial = cur + " " + word
            if self.ctx.text_extents(trial).width <= width:
                cur = trial
            else:
                lines.append(cur)
                cur = word
        lines.append(cur)
        # Hard-break any token that is still wider than the line.
        out = []
        for line in lines:
            if self.ctx.text_extents(line).width <= width:
                out.append(line)
                continue
            chunk = ""
            for ch in line:
                if chunk and self.ctx.text_extents(chunk + ch).width > width:
                    out.append(chunk)
                    chunk = ch
                else:
                    chunk += ch
            if chunk:
                out.append(chunk)
        return out

    def para(self, text: str, size: float = 9.4, leading: float = 13.0, indent: float = 0, color=INK):
        lines = self._wrap(text, CONTENT_W - indent, size)
        for line in lines:
            self.ensure(leading)
            self.ctx.set_source_rgb(*color)
            self.ctx.move_to(LEFT + indent, self.y + size)
            self.ctx.show_text(line)
            self.y += leading
        self.y += 4

    def bullet(self, text: str, size: float = 9.3):
        lines = self._wrap(text, CONTENT_W - 16, size)
        for i, line in enumerate(lines):
            self.ensure(12.6)
            self.ctx.set_source_rgb(*INK)
            self.ctx.select_font_face("DejaVu Sans", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_NORMAL)
            self.ctx.set_font_size(size)
            if i == 0:
                self.ctx.arc(LEFT + 4, self.y + 6.2, 1.5, 0, 6.3)
                self.ctx.fill()
            self.ctx.move_to(LEFT + 14, self.y + size)
            self.ctx.show_text(line)
            self.y += 12.6
        self.y += 2

    def code(self, text: str, size: float = 7.3):
        raw_lines = text.splitlines() or [""]
        wrapped = []
        for line in raw_lines:
            if line == "":
                wrapped.append("")
                continue
            wrapped.extend(self._wrap(line, CONTENT_W - 14, size, mono=True) if line.strip() else [""])
            # Preserve leading spaces by wrapping the raw line differently.
        # Re-wrap preserving indentation.
        wrapped = []
        self.ctx.select_font_face("DejaVu Sans Mono", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_NORMAL)
        self.ctx.set_font_size(size)
        max_w = CONTENT_W - 14
        for line in raw_lines:
            if self.ctx.text_extents(line).width <= max_w:
                wrapped.append(line)
                continue
            chunk = ""
            for ch in line:
                if chunk and self.ctx.text_extents(chunk + ch).width > max_w:
                    wrapped.append(chunk)
                    chunk = ch
                else:
                    chunk += ch
            wrapped.append(chunk)

        line_h = size + 2.6
        i = 0
        while i < len(wrapped):
            room = int((PAGE_H - BOTTOM - self.y - 8) / line_h)
            if room < 3:
                self._new_page()
                room = int((PAGE_H - BOTTOM - self.y - 8) / line_h)
            take = wrapped[i : i + max(room, 1)]
            block_h = len(take) * line_h + 8
            self.ctx.set_source_rgb(*CODE_BG)
            self.ctx.rectangle(LEFT, self.y, CONTENT_W, block_h)
            self.ctx.fill()
            self.ctx.set_source_rgb(0.86, 0.88, 0.90)
            self.ctx.set_line_width(0.6)
            self.ctx.rectangle(LEFT, self.y, CONTENT_W, block_h)
            self.ctx.stroke()
            ty = self.y + 4
            self.ctx.set_source_rgb(0.15, 0.15, 0.18)
            self.ctx.select_font_face("DejaVu Sans Mono", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_NORMAL)
            self.ctx.set_font_size(size)
            for line in take:
                self.ctx.move_to(LEFT + 6, ty + size)
                self.ctx.show_text(line)
                ty += line_h
            self.y += block_h + 6
            i += len(take)

    def table(self, headers, rows, widths=None, size=7.6):
        n = len(headers)
        if widths is None:
            widths = [CONTENT_W / n] * n
        else:
            scale = CONTENT_W / sum(widths)
            widths = [w * scale for w in widths]

        def cell_lines(text, width, bold=False):
            return self._wrap(str(text), width - 8, size, bold=bold)

        def row_height(values, bold=False):
            lines = max(len(cell_lines(v, widths[i], bold=bold)) for i, v in enumerate(values))
            return max(16, lines * (size + 2.4) + 6)

        def draw_row(values, bold=False, fill=None, header=False):
            h = row_height(values, bold=bold)
            if self.y + h + 1 > PAGE_H - BOTTOM:
                self._new_page()
                if not header:
                    draw_row(headers, bold=True, fill=HEAD_BG, header=True)
            if fill:
                self.ctx.set_source_rgb(*fill)
                self.ctx.rectangle(LEFT, self.y, CONTENT_W, h)
                self.ctx.fill()
            x = LEFT
            self.ctx.set_line_width(0.5)
            for i, value in enumerate(values):
                self.ctx.set_source_rgb(*RULE)
                self.ctx.rectangle(x, self.y, widths[i], h)
                self.ctx.stroke()
                lines = cell_lines(value, widths[i], bold=bold)
                self.ctx.set_source_rgb(*INK)
                self.ctx.select_font_face(
                    "DejaVu Sans",
                    cairo.FONT_SLANT_NORMAL,
                    cairo.FONT_WEIGHT_BOLD if bold else cairo.FONT_WEIGHT_NORMAL,
                )
                self.ctx.set_font_size(size)
                ty = self.y + 4
                for line in lines:
                    self.ctx.move_to(x + 4, ty + size)
                    self.ctx.show_text(line)
                    ty += size + 2.4
                x += widths[i]
            self.y += h

        if rows:
            needed = row_height(headers, bold=True) + row_height(rows[0]) + 2
            if self.y + needed > PAGE_H - BOTTOM:
                self._new_page()
        draw_row(headers, bold=True, fill=HEAD_BG, header=True)
        for idx, row in enumerate(rows):
            draw_row(row, fill=ROW_ALT if idx % 2 else None)
        self.y += 8

    def image(self, path: pathlib.Path, caption: str, max_h: float = 280):
        img = cairo.ImageSurface.create_from_png(str(path))
        iw, ih = img.get_width(), img.get_height()
        scale = min(CONTENT_W / iw, max_h / ih)
        w, h = iw * scale, ih * scale
        self.ensure(h + 22)
        self.ctx.save()
        self.ctx.translate(LEFT + (CONTENT_W - w) / 2, self.y)
        self.ctx.scale(scale, scale)
        self.ctx.set_source_surface(img, 0, 0)
        self.ctx.paint()
        self.ctx.restore()
        self.y += h + 4
        self.para(caption, size=8.2, leading=11, color=MUTED)

    def finish(self):
        self._footer()
        self.surface.finish()


def write_schema():
    parts = [
        "-- RoachBank application schema for CockroachDB v23.1",
        "-- Source: src/migrations/001_initial_schema.sql and 002_distribute_ranges.sql",
        "",
        (ROOT / "src/migrations/001_initial_schema.sql").read_text().rstrip(),
        "",
        (ROOT / "src/migrations/002_distribute_ranges.sql").read_text().rstrip(),
        "",
    ]
    SCHEMA_SQL.write_text("\n".join(parts) + "\n")


def build():
    write_schema()
    r = Report(OUT)

    r.h1("RoachBank")
    r.para("A distributed banking transfer system on CockroachDB v23.1", size=12, leading=16, color=NAVY)
    r.para("Process report and application schema", size=11, leading=14, color=GREEN)
    r.spacer(4)
    r.para("Course: Distributed Database Systems, Fall 2026")
    r.para("Faculty of Computers and Data Sciences, Alexandria University")
    r.para("Professor: Dr. Hatem. Teaching assistants: Eng. Zeina Sherif, Eng. Aly Sewelam.")
    r.para("Topic: Simple banking transfer system")
    r.para("Repository: https://github.com/Martell0x1/Distributed_Database_Final_Project_FCDS")
    r.spacer(4)
    r.para(
        "This document records how the system was designed, built, and tested. "
        "It includes the application schema as table definitions, constraints, and indexes. "
        "The same DDL is stored beside this report as results/schema.sql."
    )

    r.h2("1. Assignment and how it was met")
    r.para(
        "The brief asks for a simple application on CockroachDB v23.1, exposed as a CLI or REST API, "
        "with a schema suited to a distributed database, at least 2 to 4 nodes, handling of failed "
        "transactions, a load test that uses every node, and a demonstration that the app keeps "
        "working when a node is taken down and when many insertions happen at the same time."
    )
    r.table(
        ["Requirement", "How RoachBank meets it"],
        [
            ["Schema for a distributed database", "Random UUID keys, hash-sharded time index, covering indexes, constraints, pre-split ranges"],
            ["2 to 4 nodes", "Four CockroachDB v23.1.30 nodes, replication factor 3"],
            ["Retry failed serialization", "Retry loop for SQLSTATE 40001, with backoff and jitter"],
            ["Idempotent sends", "Idempotency-Key on writes; unique keys make a resend apply once"],
            ["Connection failover", "HAProxy readiness checks, multi-host DSN, pool recycling, retries"],
            ["Load test, all nodes used", "Per-node SQL, commit, and KV counters collected during load"],
            ["Take a node down while running", "SIGKILL, graceful stop, and HAProxy failure under load; 0 failed requests"],
            ["Multiple insertions at once", "Concurrent bulk inserts, plus same-email and same-key races"],
            ["Schema deliverable", "Section 4 of this report and results/schema.sql"],
            ["PDF process report", "This document"],
        ],
        widths=[34, 66],
    )

    r.h2("2. Process")
    r.h3("2.1 Topic and application shape")
    r.para(
        "The banking transfer topic was chosen because it exercises the failure cases named in the brief. "
        "A transfer updates two balances, writes a transfer row, and appends ledger rows. Those steps must "
        "commit together. Concurrent transfers on the same accounts produce serialization conflicts. "
        "A client or a retry loop may send the same request more than once, so each money movement needs "
        "an idempotency key. The application is a REST API in Go. No user interface is required."
    )
    r.h3("2.2 Design")
    r.para(
        "The schema was designed around CockroachDB storage behaviour. Rows are stored in key order and "
        "split into ranges. Sequential keys would concentrate inserts on the last range and on one "
        "leaseholder. Primary keys are therefore random UUIDs. Time-ordered access uses a hash-sharded "
        "index. Secondary indexes store the columns their queries read, so a lookup stays on one range. "
        "Business rules that must hold under concurrent writers are database constraints."
    )
    r.h3("2.3 Cluster")
    r.para(
        "Docker Compose starts four CockroachDB nodes, a one-shot initializer, HAProxy, and the API. "
        "Each node keeps its data in a named volume. The initializer runs cockroach init once and "
        "installs COCKROACH_LICENSE from .env when one is provided. HAProxy listens on port 26257 and "
        "balances SQL connections across the four nodes. The API listens on port 3030, applies the "
        "schema at startup, and connects first through HAProxy, then directly to the nodes if needed."
    )
    r.h3("2.4 Application")
    r.para(
        "The API creates customers and accounts, deposits and withdraws money, and transfers money "
        "between accounts. Every database operation runs inside a serializable transaction and a retry "
        "loop. Writes carry an Idempotency-Key. Amounts are decimal strings in JSON and DECIMAL(19,4) "
        "in the database, so money never passes through floating-point rounding."
    )
    r.h3("2.5 Testing")
    r.para(
        "A Go load generator creates accounts concurrently, then runs transfer workers for a fixed "
        "duration. Ten percent of successful transfers are resent with the same key and must return "
        "as replays. After each run the generator checks that money is conserved, that the number of "
        "transfer rows equals the number of successful keys, and that the global ledger is consistent. "
        "It also reads per-node metrics. Failure tests start the same load, then kill or stop a node, "
        "or kill HAProxy, and later start it again. Raw output is stored in results/."
    )

    r.h2("3. Architecture")
    r.image(ROOT / "docs/architecture.png", "Figure 1. Clients call the API. The API sends SQL through HAProxy, with direct node addresses as fallbacks.", max_h=310)
    r.bullet("Clients, including the load tester and curl, send HTTP JSON and attach an Idempotency-Key to writes.")
    r.bullet("The RoachBank API is Go 1.25 with net/http and a pgx/v5 connection pool. It applies the schema at startup and retries transient database failures.")
    r.bullet("HAProxy 3.4 balances SQL connections round-robin. Its health check is CockroachDB readiness, GET /health?ready=1, so a node that is starting, draining, or dead receives no new traffic.")
    r.bullet("Four CockroachDB v23.1.30 nodes form the cluster. Data is split into ranges. Each range has three replicas on different nodes, kept in sync with Raft. The leaseholder serves reads and coordinates writes. A write commits when a quorum of 2 of 3 replicas has persisted it.")
    r.para(
        "Because a range needs only 2 of its 3 replicas, the cluster continues when any one node fails. "
        "With four nodes, the surviving nodes can also recreate missing replicas if a node stays down."
    )
    r.table(
        ["Component", "Role", "Address"],
        [
            ["REST API", "Banking operations", "localhost:3030"],
            ["HAProxy", "SQL load balancer", "localhost:26257"],
            ["HAProxy stats", "Backend status", "localhost:8404/stats"],
            ["cockroach1", "Cluster node, SQL and admin UI", "localhost:26258 and :8080"],
            ["cockroach2", "Cluster node, SQL and admin UI", "localhost:26259 and :8081"],
            ["cockroach3", "Cluster node, SQL and admin UI", "localhost:26260 and :8082"],
            ["cockroach4", "Cluster node, SQL and admin UI", "localhost:26261 and :8083"],
        ],
        widths=[22, 42, 36],
    )

    r.h2("4. Application schema")
    r.para(
        "The application database is named roachbank. It has four tables: customers, accounts, "
        "transfers, and account_transactions. The DDL below is the schema applied by the API. "
        "Every statement is idempotent, so it can run on every start."
    )

    r.h3("4.1 customers")
    r.para("A bank customer. Email identifies the person and must be unique.")
    r.table(
        ["Column", "Type", "Rules"],
        [
            ["id", "UUID", "Primary key. Default gen_random_uuid()."],
            ["full_name", "STRING", "Required."],
            ["email", "STRING", "Required. Unique. CHECK (email LIKE '%_@_%')."],
            ["phone", "STRING", "Optional."],
            ["created_at", "TIMESTAMPTZ", "Required. Default now()."],
            ["updated_at", "TIMESTAMPTZ", "Required. Default now()."],
        ],
        widths=[22, 20, 58],
    )
    r.para("Constraints: customers_pkey, customers_email_key, customers_email_format.")

    r.h3("4.2 accounts")
    r.para("One balance owned by one customer. The balance is stored on the row for constant-time reads.")
    r.table(
        ["Column", "Type", "Rules"],
        [
            ["id", "UUID", "Primary key. Default gen_random_uuid()."],
            ["customer_id", "UUID", "Required. Foreign key to customers(id)."],
            ["account_number", "STRING", "Required. Unique."],
            ["balance", "DECIMAL(19,4)", "Required. Default 0. CHECK (balance >= 0)."],
            ["currency", "STRING(3)", "Required. Default 'USD'."],
            ["status", "STRING", "Required. Default 'active'. CHECK in active, frozen, closed."],
            ["created_at", "TIMESTAMPTZ", "Required. Default now()."],
            ["updated_at", "TIMESTAMPTZ", "Required. Default now()."],
        ],
        widths=[24, 22, 54],
    )
    r.para(
        "Index accounts_customer_idx on (customer_id), storing account_number, balance, currency, and status, "
        "so listing a customer's accounts is answered from the index."
    )

    r.h3("4.3 transfers")
    r.para("One row per completed transfer. The idempotency key makes a repeated send resolve to the same row.")
    r.table(
        ["Column", "Type", "Rules"],
        [
            ["id", "UUID", "Primary key. Default gen_random_uuid(), or derived from the idempotency key."],
            ["idempotency_key", "STRING", "Required. Unique."],
            ["from_account_id", "UUID", "Required. Foreign key to accounts(id)."],
            ["to_account_id", "UUID", "Required. Foreign key to accounts(id). Must differ from the source."],
            ["amount", "DECIMAL(19,4)", "Required. CHECK (amount > 0)."],
            ["currency", "STRING(3)", "Required."],
            ["status", "STRING", "Required. Default 'completed'. CHECK in completed, failed."],
            ["created_at", "TIMESTAMPTZ", "Required. Default now()."],
        ],
        widths=[24, 22, 54],
    )
    r.bullet("transfers_from_idx on (from_account_id, created_at DESC), storing destination, amount, currency, and status.")
    r.bullet("transfers_to_idx on (to_account_id, created_at DESC), storing source, amount, currency, and status.")
    r.bullet("transfers_created_idx on (created_at DESC) USING HASH, so recent-transfer scans spread across ranges.")

    r.h3("4.4 account_transactions")
    r.para(
        "Append-only ledger. Each balance change writes one row in the same transaction as the balance update. "
        "A transfer writes a debit row and a credit row. A deposit or withdrawal writes its own row and stores "
        "the idempotency key on that row. transfer_id is empty for deposits and withdrawals."
    )
    r.table(
        ["Column", "Type", "Rules"],
        [
            ["id", "UUID", "Primary key. Default gen_random_uuid()."],
            ["account_id", "UUID", "Required. Foreign key to accounts(id)."],
            ["transfer_id", "UUID", "Optional. Foreign key to transfers(id)."],
            ["idempotency_key", "STRING", "Optional. Unique. Used by deposits and withdrawals."],
            ["type", "STRING", "Required. CHECK in debit, credit, deposit, withdrawal."],
            ["amount", "DECIMAL(19,4)", "Required. CHECK (amount > 0)."],
            ["balance_after", "DECIMAL(19,4)", "Required. Balance after this change."],
            ["created_at", "TIMESTAMPTZ", "Required. Default now()."],
        ],
        widths=[24, 22, 54],
    )
    r.bullet("account_transactions_account_idx on (account_id, created_at DESC), storing transfer_id, type, amount, and balance_after.")
    r.bullet("account_transactions_transfer_idx on (transfer_id).")

    r.h3("4.5 Relationships")
    r.table(
        ["From", "To", "Cardinality", "Meaning"],
        [
            ["customers.id", "accounts.customer_id", "one to many", "A customer owns accounts."],
            ["accounts.id", "transfers.from_account_id", "one to many", "An account sends transfers."],
            ["accounts.id", "transfers.to_account_id", "one to many", "An account receives transfers."],
            ["accounts.id", "account_transactions.account_id", "one to many", "An account has ledger rows."],
            ["transfers.id", "account_transactions.transfer_id", "one to many, optional", "A transfer writes debit and credit rows."],
        ],
        widths=[28, 30, 22, 20],
    )

    r.h3("4.6 Distribution settings")
    r.para(
        "The database is configured with num_replicas = 3, so every range keeps three copies and can "
        "survive the loss of one replica. The accounts, transfers, and account_transactions tables are "
        "pre-split at UUID boundaries 40000000-..., 80000000-..., and c0000000-..., then scattered, so "
        "leaseholders are spread across nodes from the start."
    )
    r.para("Leaseholders of roachbank ranges observed before the node-crash test:")
    r.table(
        ["Node id", "roachbank leaseholders"],
        [["1", "2"], ["2", "6"], ["3", "3"], ["4", "4"]],
        widths=[40, 60],
    )

    r.h3("4.7 Why this schema fits a distributed database")
    r.bullet("Random UUID primary keys spread inserts over ranges and nodes. A sequential key would send every new row to the last range and create a write hotspot.")
    r.bullet("Rows created with an idempotency key receive a UUID derived from that key by SHA-256, formatted as a UUID. The value is still spread across the key space, and a duplicate insert collides on the primary key.")
    r.bullet("The hash-sharded index on transfers.created_at prefixes the index key with a hash bucket, so increasing timestamps land in different ranges.")
    r.bullet("Covering indexes keep a lookup on one range. Without STORING, the query would follow the primary key, whose leaseholder may be on another node.")
    r.bullet("CHECK, UNIQUE, and foreign-key constraints enforce the invariants even when several API connections race through different gateway nodes.")
    r.bullet("DECIMAL(19,4) keeps money exact.")
    r.bullet("The balance and the ledger are updated together. GET /stats checks, in one snapshot, that the sum of balances equals deposits minus withdrawals.")

    r.h2("5. Handling failed transactions")
    r.h3("5.1 Retry on serialization failure")
    r.para(
        "CockroachDB runs transactions at SERIALIZABLE isolation. When two transactions conflict in a way "
        "that cannot be serialized, one is aborted with SQLSTATE 40001. Retrying that transaction is the "
        "client's responsibility. database.ExecuteTx begins a serializable transaction, runs the operation, "
        "commits, and repeats the whole transaction when the error is transient."
    )
    r.table(
        ["Error", "Class", "Action"],
        [
            ["40001 serialization failure", "Serialization", "Retry the whole transaction"],
            ["40003 statement completion unknown", "Ambiguous", "Retry; safe because writes are idempotent"],
            ["08xxx, 57P01, 57P02, 57P03, connection errors", "Connection", "Retry on a fresh pooled connection"],
            ["Attempt exceeded its 6 second deadline", "Timeout", "Retry"],
            ["Constraint, not found, insufficient funds", "Business", "Return the error; do not retry"],
        ],
        widths=[42, 20, 38],
    )
    r.para(
        "The loop allows up to 15 attempts. Backoff starts at 20 ms, doubles, and is capped at 2 seconds, "
        "with full jitter so concurrent clients do not retry together. Each attempt has a 6 second deadline, "
        "inside a 25 second request deadline. Counters are exposed on GET /metrics."
    )
    r.para(
        "The transfer does the debit, the credit, the transfers insert, and both ledger inserts in one SQL "
        "statement using data-modifying CTEs. Locks are held for that statement and the commit. An earlier "
        "version used SELECT FOR UPDATE and then four statements; under the same load it waited about 2.6 "
        "seconds on locks on average. The single-statement version reduced median latency from about 440 ms "
        "to about 300 ms. Insufficient funds needs no extra read: CHECK (balance >= 0) rejects the statement, "
        "and SQLSTATE 23514 is returned as HTTP 422."
    )

    r.h3("5.2 Idempotent sends")
    r.para(
        "A retry is safe only when running the operation twice has the same effect as running it once. "
        "If a connection dies during COMMIT, the client cannot tell whether the commit happened. The retry "
        "loop resends in that case, so the write must be idempotent."
    )
    r.bullet("Every money movement requires an Idempotency-Key header, or the same value in the JSON body.")
    r.bullet("The transaction first looks up the key. If the key exists and the payload matches, the stored result is returned with HTTP 200 and Idempotent-Replayed: true. If the payload differs, the API returns HTTP 409.")
    r.bullet("Otherwise the operation runs, and the new row's primary key is derived from the key.")
    r.bullet("If two requests with the same key race, both may miss the lookup. One then fails on the unique or primary key, or receives 40001. The loser retries, finds the winner's row, and returns it as a replay.")
    r.bullet("Customer and account creation accept an optional key in the same way. Email uniqueness is enforced separately and returns HTTP 409.")
    r.para(
        "Because writes are idempotent, a client may resend safely. The load tester resends with the same "
        "key after a 5xx or network error. The API returns 503 with Retry-After only when its own retries "
        "are exhausted."
    )

    r.h3("5.3 Connection failover")
    r.para("Failover is handled at three layers.")
    r.bullet("HAProxy checks GET /health?ready=1 every 2 seconds and marks a node down after 2 failures. A draining node returns 503, so new sessions stop before it exits. on-marked-down shutdown-sessions closes open sessions on a dead node, so clients see a connection error immediately. Addresses are resolved again through Docker DNS, so HAProxy can start while a node is down and can find it after a restart.")
    r.bullet("The connection string lists several hosts: haproxy:26257, then cockroach1 through cockroach4 on port 26257. The driver tries them in order when opening a connection. If HAProxy itself fails, new connections go directly to the nodes.")
    r.bullet("The pool discards broken connections, and the retry loop repeats the operation on a fresh connection. Health checks every 5 seconds remove dead idle connections. A maximum connection lifetime of 5 minutes, with up to 1 minute of jitter, recycles connections so the pool can move onto a node that has returned.")
    r.para(
        "Nodes use stop_grace_period of 60 seconds, so docker stop lets CockroachDB move leases and finish "
        "in-flight SQL. Docker's default stop timeout is 10 seconds."
    )

    r.h2("6. Testing and results")
    r.para(
        "All four nodes, HAProxy, the API, and the load generator ran on one machine with 8 cores and "
        "7.5 GB of RAM, of which about 4 GB was in swap during the tests. Disk fsync p99 was about 110 ms, "
        "and Raft log-commit p99 was about 340 ms. Each committed transfer waits for several Raft round "
        "trips that include an fsync, so throughput of about 50 to 65 transfers per second is limited by "
        "that disk. CPU per node stayed around 15 to 22 percent. The tests measure correctness and "
        "availability under failure, and whether every node does work."
    )

    r.h3("6.1 Concurrent insertions")
    r.para("Each load run starts with concurrent inserts.")
    r.table(
        ["Test", "Result"],
        [
            ["1000 customers, 1000 accounts, and 1000 deposits by 48 workers", "Finished in 14.8 s; all succeeded"],
            ["20 simultaneous inserts with the same email and different keys", "1 created, 19 rejected with HTTP 409"],
            ["20 simultaneous sends with the same idempotency key", "1 created, 19 replayed, 1 distinct id"],
        ],
        widths=[58, 42],
    )
    r.para(
        "The unique constraint, evaluated inside serializable transactions that may reach different "
        "gateway nodes, admits one winner. Concurrent sends with the same key converge on one row."
    )

    r.h3("6.2 Load test and node utilisation")
    r.para("Command: scripts/loadtest.sh -accounts 1000 -workers 48 -duration 60s. Output: results/load1000.txt.")
    r.table(
        ["Metric", "Value"],
        [
            ["Successful transfers", "3,997 (64.7 per second)"],
            ["Failed requests", "0"],
            ["Duplicate resends detected as replays", "378 of 378"],
            ["Latency p50 / p95 / p99", "626 / 1239 / 1848 ms"],
            ["Serialization / timeout retries recorded", "72 / 9"],
            ["Money conserved, exactly-once, ledger consistent", "All checks passed"],
        ],
        widths=[55, 45],
    )
    r.table(
        ["Node id", "SQL statements", "Share of SQL", "Commits", "KV batches", "CPU"],
        [
            ["1", "8,440", "26.9%", "1,980", "49,519", "18.0%"],
            ["3", "11,308", "36.1%", "2,669", "45,488", "19.5%"],
            ["2", "6,517", "20.8%", "1,547", "13,873", "13.8%"],
            ["4", "5,085", "16.2%", "1,200", "32,811", "14.5%"],
        ],
        widths=[16, 20, 18, 16, 16, 14],
    )
    r.para(
        "Every node served SQL as a gateway and executed KV batches as leaseholder. HAProxy spreads "
        "connections round-robin. Shares are not exactly 25 percent because pooled connections stay "
        "open, and a busy connection runs more statements. In the shorter baseline run "
        "(results/baseline.txt, 100 accounts, 32 workers, 45 seconds), SQL shares were 24.2, 30.1, "
        "24.0, and 21.6 percent, with 2,205 successful transfers, 0 failures, and all invariant checks passing."
    )

    r.h3("6.3 Node crash under load")
    r.para(
        "Command: scripts/node_failure_test.sh cockroach2 kill. The run used 500 accounts and 32 workers "
        "for 90 seconds. cockroach2, node id 3, was killed at about 20 seconds and restarted at about "
        "70 seconds. Output: results/node_failure_kill_full.txt."
    )
    r.image(ROOT / "docs/failover_timelines.png", "Figure 2. Throughput during the node crash, the graceful stop, and the HAProxy failure.", max_h=340)
    r.table(
        ["Metric", "Value"],
        [
            ["Successful transfers", "5,625 (62.1 per second)"],
            ["Failed requests seen by the client", "0"],
            ["Client resends needed", "0"],
            ["Duplicate resends detected", "536 of 536"],
            ["Retries recorded", "11 connection, 12 timeout, 1 ambiguous commit, 55 serialization"],
            ["Invariant checks", "All passed"],
        ],
        widths=[48, 52],
    )
    r.para(
        "For about 4 to 5 seconds after the kill, throughput fell to zero. Requests whose ranges had "
        "their lease on the killed node waited until that node's liveness record expired and a surviving "
        "replica acquired the lease. Those requests were retried by the API after a timeout or a "
        "connection error. Within about 6 seconds, throughput returned to the earlier level and continued "
        "on the remaining three nodes. HAProxy marked cockroach2 down and sent sessions to the other nodes."
    )
    r.para(
        "One retry was an ambiguous commit: a COMMIT was in flight when the node died. The retry found "
        "the transfer's idempotency key already committed and returned that result as a replay. "
        "When the node restarted, it rejoined, caught up through Raft, and HAProxy marked it up again. "
        "Leases return gradually, and pooled connections return as they are recycled."
    )
    r.para(
        "While the node was down, cluster status showed node 3 as DOWN with 0 ranges and 0 leases, "
        "and HAProxy listed cockroach2 as MAINT. The surviving nodes held the roachbank leaseholders."
    )

    r.h3("6.4 Graceful node shutdown under load")
    r.para(
        "Command: scripts/node_failure_test.sh cockroach4 stop. The run lasted 75 seconds. cockroach4, "
        "node id 4, received SIGTERM at about 15 seconds. Output: results/node_failure_stop_full.txt."
    )
    r.table(
        ["Metric", "Value"],
        [
            ["Successful transfers", "4,269 (56.6 per second)"],
            ["Failed requests", "0"],
            ["Lowest one-second throughput", "30 per second; no second with zero throughput"],
            ["Latency p50 / p99 / max", "463 / 1565 / 3379 ms"],
            ["Duplicate resends detected", "392 of 392"],
            ["Invariant checks", "All passed"],
        ],
        widths=[42, 58],
    )
    r.para(
        "While draining, the node reports that it is not ready, so HAProxy stops sending it new sessions. "
        "It transfers its leases to other replicas, lets in-flight statements finish, and then closes "
        "client connections with SQLSTATE 57P01, which the API retries on another node. Requests do not "
        "wait for lease expiry. With the default 10 second stop timeout, the node was killed before it "
        "finished draining and a short stall appeared. That observation is why the stop grace period is 60 seconds."
    )

    r.h3("6.5 Load balancer failure")
    r.para(
        "Command: scripts/node_failure_test.sh cockroach-haproxy kill. HAProxy was killed at about "
        "11 seconds and restarted at about 43 seconds. Output: results/haproxy_failure_full.txt."
    )
    r.table(
        ["Metric", "Value"],
        [
            ["Successful transfers", "2,581 (56.5 per second)"],
            ["Failed requests", "0"],
            ["Duplicate resends detected", "257 of 257"],
            ["Invariant checks", "All passed"],
        ],
        widths=[48, 52],
    )
    r.para(
        "Connections through HAProxy broke together. The API retried each affected transaction on a new "
        "connection. Because the connection string lists the nodes after haproxy, new connections went "
        "directly to the cluster, mostly to cockroach1, which handled 76.9 percent of SQL statements "
        "during that run. The other nodes continued to execute KV work as leaseholders. Throughput showed "
        "no visible drop."
    )
    r.table(
        ["Node", "SQL statements", "Share of SQL", "KV batches"],
        [
            ["cockroach1", "10,876", "76.9%", "24,014"],
            ["cockroach2", "695", "4.9%", "25,910"],
            ["cockroach3", "717", "5.1%", "26,831"],
            ["cockroach4", "1,855", "13.1%", "13,089"],
        ],
        widths=[28, 24, 24, 24],
    )

    r.h3("6.6 Contention on hot accounts")
    r.para(
        "Command: scripts/loadtest.sh -accounts 50 -hot 4 -workers 32 -duration 30s -dup 0. "
        "All transfers move between only 4 accounts. Output: results/hotspot.log."
    )
    r.table(
        ["Metric", "Value"],
        [
            ["Successful transfers", "377 (11.6 per second)"],
            ["Failed requests", "0"],
            ["Latency p50 / p99", "2.27 s / 8.5 s"],
            ["Serialization retries on /metrics at the end of the run", "111, cumulative since API start"],
            ["Invariant checks", "All passed"],
            ["SQL share by node", "26.8%, 27.7%, 22.9%, 22.5%"],
        ],
        widths=[58, 42],
    )
    r.para(
        "When every transaction conflicts with almost every other one, CockroachDB queues writers on "
        "row locks and aborts some transactions with 40001. The retry loop absorbs those aborts. "
        "Throughput falls to what serial execution on four rows allows, and the invariant checks still pass. "
        "All four nodes continued to receive SQL during this run."
    )

    r.h2("7. Observations")
    r.bullet("Serialization conflicts appeared in the recorded runs, including under ordinary load. The retry loop turns those aborts into completed requests.")
    r.bullet("Retries after a connection failure during COMMIT are safe because every write is keyed. The crash test recorded one ambiguous commit, and the idempotency key identified the transfer that had already committed.")
    r.bullet("Keeping the transfer in one statement shortens lock time and reduces round trips.")
    r.bullet("A drained node does not stall throughput. A crashed node stalls for a few seconds while its leases expire.")
    r.bullet("Health checks plus immediate session shutdown keep requests from waiting on a dead connection until a TCP timeout.")
    r.bullet("After recovery, leases and pooled connections return gradually. A bounded connection lifetime lets the pool rebalance.")
    r.bullet("Recent CockroachDB v23.1 patch releases throttle an unlicensed cluster 7 days after initialization. The init job installs a license from .env when one is provided. Recreating the volumes with docker compose down -v also resets that timer.")

    r.h2("8. How to reproduce")
    r.code(
        "cp .env.example .env\n"
        "docker compose up -d --build\n"
        "scripts/cluster_status.sh\n"
        "scripts/demo.sh\n"
        "scripts/loadtest.sh -accounts 1000 -workers 48 -duration 60s\n"
        "scripts/node_failure_test.sh cockroach2 kill\n"
        "scripts/node_failure_test.sh cockroach4 stop\n"
        "scripts/node_failure_test.sh cockroach-haproxy kill\n"
        "scripts/loadtest.sh -accounts 50 -hot 4 -workers 32 -duration 30s -dup 0"
    )
    r.para(
        "The API is at http://localhost:3030. SQL through HAProxy is on localhost:26257. "
        "The CockroachDB admin pages are on ports 8080 through 8083. HAProxy statistics are at "
        "http://localhost:8404/stats."
    )

    r.h2("9. Application schema SQL")
    r.para(
        "The following statements are the application schema. They are also saved as results/schema.sql."
    )
    r.code(SCHEMA_SQL.read_text(), size=6.7)

    r.h2("10. References")
    r.bullet("CockroachDB Transaction Retry Error Reference. https://www.cockroachlabs.com/docs/stable/transaction-retry-error-reference")
    r.bullet("CockroachDB v23.1 documentation: hash-sharded indexes, replication, and node shutdown. https://www.cockroachlabs.com/docs/v23.1/")
    r.bullet("pgx v5. https://github.com/jackc/pgx")
    r.bullet("HAProxy 3.4 documentation. https://docs.haproxy.org/3.4/intro.html")
    r.bullet("D. Ongaro and J. Ousterhout, In Search of an Understandable Consensus Algorithm (Raft). https://raft.github.io/")

    r.finish()
    print("wrote", OUT)
    print("wrote", SCHEMA_SQL)


if __name__ == "__main__":
    build()
