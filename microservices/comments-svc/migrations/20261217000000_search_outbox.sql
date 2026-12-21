-- The changes to comments that the search index has yet to take. A trigger queues the id of every comment that is
-- created, deleted, or changed in what the index keeps of it (its post's visibility included), in the change's own
-- transaction, so that no change can be lost on its way to the index. search-svc reads the queue (listChanges) and
-- takes off it what it indexed (ackChanges); a new index queues every comment (queueReindex). The trigger writes to the
-- outbox of its table's schema, since queries name their schema rather than rely on search_path.
CREATE TABLE "search_outbox" (
    "seq" BIGSERIAL NOT NULL,
    "record" UUID NOT NULL,
    "created_at" TIMESTAMPTZ(6) NOT NULL DEFAULT CURRENT_TIMESTAMP,

    CONSTRAINT "search_outbox_pkey" PRIMARY KEY ("seq")
);

CREATE OR REPLACE FUNCTION "queue_search_change"() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    EXECUTE format('INSERT INTO %I."search_outbox" ("record") VALUES ($1)', TG_TABLE_SCHEMA)
        USING CASE WHEN TG_OP = 'DELETE' THEN OLD."id" ELSE NEW."id" END;
    RETURN NULL;
END;
$$;

CREATE TRIGGER "comments_search_outbox"
    AFTER INSERT OR DELETE OR UPDATE OF "text", "author", "post", "post_draft", "post_author", "created_at" ON "comments"
    FOR EACH ROW EXECUTE FUNCTION "queue_search_change"();
