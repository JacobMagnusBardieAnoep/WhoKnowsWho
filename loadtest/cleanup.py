"""Prints the SQL that finds, and then deletes, what one load test run left in the database:
its users and the searches it logged. Pipe the output into psql on the VM.

    # 1. Count (changes nothing). The prefix is in the last line k6 prints.
    python3 loadtest/cleanup.py --prefix ltmxos97d4_ \
        --from 2026-12-15T14:14:30Z --to 2026-12-15T14:44:45Z | ssh <vm> \
        'cd /srv/whoknows && ENV_FILE=.env docker compose exec -T db psql -U postgres -X -q -v ON_ERROR_STOP=1'

    # 2. Delete, giving the counts from step 1. One transaction: if either count differs,
    #    nothing is deleted.
    python3 loadtest/cleanup.py ... --delete --users 898 --searches 4780 | ssh <vm> '...'

A search counts as the test's when it was logged between --from and --to and its text is one of
the test's queries (queries.tsv, decoded). A real visitor's search in that window stays, unless
it is word for word one of the simulator's.
"""

import argparse
import csv
import re
import sys
from datetime import datetime
from pathlib import Path
from urllib.parse import unquote_plus

QUERIES_FILE = Path(__file__).with_name('queries.tsv')


def iso_utc(text):
    return datetime.fromisoformat(text.replace('Z', '+00:00')).isoformat()


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument('--prefix', required=True, help='the users\' prefix, e.g. ltmxos97d4_')
    p.add_argument('--from', dest='start', required=True, type=iso_utc, help='test start, UTC')
    p.add_argument('--to', dest='end', required=True, type=iso_utc, help='test end, UTC')
    p.add_argument('--delete', action='store_true', help='delete instead of count')
    p.add_argument('--users', type=int, help='expected number of users (with --delete)')
    p.add_argument('--searches', type=int, help='expected number of searches (with --delete)')
    a = p.parse_args()

    # setup() in simulator.js makes the prefix: "lt", the start time in base 36, "_". Anything
    # else could match real users.
    if not re.fullmatch(r'lt[0-9a-z]{6,}_', a.prefix):
        p.error(f'{a.prefix!r} does not look like a load test prefix (lt<letters and digits>_)')
    if a.delete and (a.users is None or a.searches is None):
        p.error('--delete needs --users and --searches, the counts from a run without --delete')

    queries = sorted({unquote_plus(line.split('\t', 1)[1]) for line in
                      QUERIES_FILE.read_text(encoding='utf-8').splitlines() if '\t' in line})
    users = f"username LIKE '{a.prefix.replace('_', chr(92) + '_')}%'"
    searches = f"searched_at BETWEEN '{a.start}' AND '{a.end}' AND query IN (SELECT query FROM q)"

    out = sys.stdout
    out.write('BEGIN;\nCREATE TEMP TABLE q (query text) ON COMMIT DROP;\nCOPY q FROM STDIN WITH (FORMAT csv);\n')
    w = csv.writer(out, lineterminator='\n')
    for q in queries:
        w.writerow([q])
    out.write('\\.\n')
    if not a.delete:
        out.write(f'SELECT (SELECT count(*) FROM users WHERE {users}) AS users,\n'
                  f'       (SELECT count(*) FROM search_log WHERE {searches}) AS searches;\n'
                  'ROLLBACK;\n')
        return
    out.write(f"""DO $$
DECLARE u int; s int;
BEGIN
  DELETE FROM users WHERE {users};
  GET DIAGNOSTICS u = ROW_COUNT;
  DELETE FROM search_log WHERE {searches};
  GET DIAGNOSTICS s = ROW_COUNT;
  IF u <> {a.users} OR s <> {a.searches} THEN
    RAISE EXCEPTION 'expected {a.users} users and {a.searches} searches, found % and %: nothing deleted', u, s;
  END IF;
  RAISE NOTICE 'deleted % users and % searches', u, s;
END $$;
COMMIT;
""")


if __name__ == '__main__':
    main()
