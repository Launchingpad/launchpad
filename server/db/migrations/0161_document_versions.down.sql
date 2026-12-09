-- LAUN-303: reverses 0161. Every stored document version and every thread
-- quote and resolved state is lost (the live documents and comments stay).
DROP TABLE document_comment_threads;
DROP TABLE document_versions;
