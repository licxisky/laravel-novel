CREATE TABLE IF NOT EXISTS "users" ("id" integer primary key autoincrement not null, "name" varchar not null, "email" varchar not null, "email_verified_at" datetime, "password" varchar not null, "remember_token" varchar, "created_at" datetime, "updated_at" datetime);
CREATE UNIQUE INDEX IF NOT EXISTS "users_email_unique" on "users" ("email");
CREATE TABLE IF NOT EXISTS "book_sources" ("id" integer primary key autoincrement not null, "origin" varchar not null, "name" varchar not null, "rules" text, "enabled" tinyint(1) not null default '1', "created_at" datetime, "updated_at" datetime, "last_check" datetime, "blocked_until" datetime, "latency" integer, "successes" integer not null default '0', "failures" integer not null default '0', "streak" integer not null default '0', "last_error" varchar, "preview" text);
CREATE UNIQUE INDEX IF NOT EXISTS "book_sources_origin_unique" on "book_sources" ("origin");
CREATE TABLE IF NOT EXISTS "chapters" ("id" integer primary key autoincrement not null, "novel_id" integer not null, "position" integer not null, "title" varchar not null, "url" text not null, "content" text, "created_at" datetime, "updated_at" datetime, "volume" varchar, "fetch_error" varchar, "repaired_from" varchar, foreign key("novel_id") references "novels"("id") on delete cascade);
CREATE UNIQUE INDEX IF NOT EXISTS "chapters_novel_id_position_unique" on "chapters" ("novel_id", "position");
CREATE TABLE IF NOT EXISTS "reading_records" ("id" integer primary key autoincrement not null, "reader" varchar not null, "novel_id" integer not null, "chapter_id" integer, "progress" integer not null default '0', "read_at" datetime, "shelved_at" datetime, "folder" varchar, "following" tinyint(1) not null default '1', "seen_at" datetime, foreign key("novel_id") references "novels"("id") on delete cascade, foreign key("chapter_id") references "chapters"("id") on delete set null);
CREATE UNIQUE INDEX IF NOT EXISTS "reading_records_reader_novel_id_unique" on "reading_records" ("reader", "novel_id");
CREATE TABLE IF NOT EXISTS "search_histories" ("id" integer primary key autoincrement not null, "reader" varchar not null, "term" varchar not null, "book_source_id" integer, "searched_at" datetime not null, foreign key("book_source_id") references "book_sources"("id") on delete cascade);
CREATE INDEX IF NOT EXISTS "search_histories_reader_index" on "search_histories" ("reader");
CREATE TABLE IF NOT EXISTS "novels" ("id" integer primary key autoincrement not null, "book_source_id" integer not null, "url" text not null, "title" varchar not null, "author" varchar not null, "category" varchar not null default ('其他'), "intro" text, "cover" integer, "url_hash" varchar not null, "created_at" datetime, "updated_at" datetime, "cover_url" text, "owner_id" integer, "search_title" varchar, "search_terms" text, "aliases" varchar, "tags" varchar, "edition" varchar, "status" varchar, "words" integer, "latest" varchar, "published_at" datetime, "checked_at" datetime, "next_check_at" datetime, "sync_error" varchar, "work_key" varchar, foreign key("book_source_id") references "book_sources"("id") on delete cascade on update no action, foreign key("owner_id") references "users"("id") on delete cascade);
CREATE UNIQUE INDEX IF NOT EXISTS "novels_url_hash_unique" on "novels" ("url_hash");
CREATE INDEX IF NOT EXISTS "novels_search_title_index" on "novels" ("search_title");
CREATE INDEX IF NOT EXISTS "novels_work_key_index" on "novels" ("work_key");
CREATE TABLE IF NOT EXISTS "rule_versions" ("id" integer primary key autoincrement not null, "book_source_id" integer not null, "name" varchar not null, "rules" text not null, "created_at" datetime not null, foreign key("book_source_id") references "book_sources"("id") on delete cascade);
CREATE TABLE IF NOT EXISTS "collection_tasks" ("id" integer primary key autoincrement not null, "novel_id" integer not null, "state" varchar not null, "mode" varchar not null, "done" integer not null default '0', "failed" integer not null default '0', "error" varchar, "created_at" datetime, "updated_at" datetime, "retries" integer not null default '0', "retry_at" datetime, foreign key("novel_id") references "novels"("id") on delete cascade);
CREATE INDEX IF NOT EXISTS "collection_tasks_state_index" on "collection_tasks" ("state");
CREATE TABLE IF NOT EXISTS "search_misses" ("term" varchar not null, "hits" integer not null default '0', primary key ("term"));
CREATE TABLE IF NOT EXISTS "bookmarks" ("id" integer primary key autoincrement not null, "reader" varchar not null, "chapter_id" integer not null, "progress" integer not null, "note" text, "created_at" datetime not null, foreign key("chapter_id") references "chapters"("id") on delete cascade);
CREATE INDEX IF NOT EXISTS "bookmarks_reader_index" on "bookmarks" ("reader");
CREATE TABLE IF NOT EXISTS "reading_days" ("reader" varchar not null, "day" date not null, "seconds" integer not null default '0', primary key ("reader", "day"));
CREATE TABLE IF NOT EXISTS "book_lists" ("id" integer primary key autoincrement not null, "user_id" integer not null, "name" varchar not null, "public" tinyint(1) not null default '0', "created_at" datetime not null, foreign key("user_id") references "users"("id") on delete cascade);
CREATE TABLE IF NOT EXISTS "list_books" ("book_list_id" integer not null, "novel_id" integer not null, foreign key("book_list_id") references "book_lists"("id") on delete cascade, foreign key("novel_id") references "novels"("id") on delete cascade, primary key ("book_list_id", "novel_id"));
CREATE TABLE IF NOT EXISTS "comments" ("id" integer primary key autoincrement not null, "user_id" integer not null, "novel_id" integer not null, "chapter_id" integer, "rating" integer, "body" text not null, "hidden" tinyint(1) not null default '0', "created_at" datetime not null, foreign key("user_id") references "users"("id") on delete cascade, foreign key("novel_id") references "novels"("id") on delete cascade, foreign key("chapter_id") references "chapters"("id") on delete cascade);
CREATE TABLE IF NOT EXISTS "feedback" ("id" integer primary key autoincrement not null, "reader" varchar not null, "chapter_id" integer, "comment_id" integer, "book_list_id" integer, "reason" varchar not null, "resolved" tinyint(1) not null default '0', "created_at" datetime not null, foreign key("chapter_id") references "chapters"("id") on delete cascade, foreign key("comment_id") references "comments"("id") on delete cascade, foreign key("book_list_id") references "book_lists"("id") on delete cascade);
CREATE TABLE IF NOT EXISTS "submissions" ("id" integer primary key autoincrement not null, "user_id" integer not null, "novel_id" integer, "title" varchar not null, "author" varchar not null, "category" varchar not null, "intro" text, "heading" varchar not null, "body" text not null, "complete" tinyint(1) not null default '0', "state" varchar not null default 'draft', "reason" varchar, "created_at" datetime, "updated_at" datetime, foreign key("user_id") references "users"("id") on delete cascade, foreign key("novel_id") references "novels"("id") on delete cascade);
CREATE INDEX IF NOT EXISTS "submissions_state_index" on "submissions" ("state");
CREATE INDEX IF NOT EXISTS "collection_tasks_retry_at_index" on "collection_tasks" ("retry_at");
CREATE TABLE IF NOT EXISTS go_sessions (
 token TEXT PRIMARY KEY, reader TEXT NOT NULL, csrf TEXT NOT NULL, expires INTEGER NOT NULL, notice TEXT
);
CREATE INDEX IF NOT EXISTS session_expiry ON go_sessions(expires);
CREATE TABLE IF NOT EXISTS go_cache (key TEXT PRIMARY KEY, value BLOB, expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS chapters_book_error ON chapters(novel_id,fetch_error);
CREATE INDEX IF NOT EXISTS records_by_book ON reading_records(novel_id,following);

CREATE TABLE IF NOT EXISTS scan_plans (
    source_id integer primary key references book_sources(id) on delete cascade,
    enabled integer not null default 1,
    minutes integer not null, interval_ms integer not null, daily integer not null,
    channels text not null, pages integer not null, download text not null,
    pattern text not null default '', first_id integer not null default 0,
    last_id integer not null default 0, cursor integer not null default 0,
    next_run text, started text, finished text, error text,
    discovered integer not null default 0, scanned integer not null default 0
);
CREATE TABLE IF NOT EXISTS scan_books (
    novel_id integer primary key references novels(id) on delete cascade,
    listed integer not null default 1, needs_fill integer not null default 1,
    baseline integer, gaps integer not null default 0,
    lag_minutes integer, cancelled integer not null default 0
);
CREATE TABLE IF NOT EXISTS source_pacing (
    source_id integer primary key references book_sources(id) on delete cascade,
    last_ms integer not null, day text, used integer not null default 0
);
CREATE INDEX IF NOT EXISTS collection_tasks_book_state on collection_tasks(novel_id,state);
CREATE INDEX IF NOT EXISTS records_book_read on reading_records(novel_id,read_at);
CREATE VIEW IF NOT EXISTS source_quality AS
    select s.id, q.lag,
        case when s.rules is null then 110
             when s.blocked_until > datetime('now','+8 hours') then -1
             else (80*(s.successes+1)/(s.successes+s.failures+2))
             + max(0,10-coalesce(s.latency,1000)/500)
             + max(0,10-coalesce(q.lag,300)/60) end score
    from book_sources s left join (
        select n.book_source_id, cast(avg(b.lag_minutes) as integer) lag
        from scan_books b join novels n on n.id=b.novel_id group by n.book_source_id
    ) q on q.book_source_id=s.id;
