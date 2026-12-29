-- +goose Up
CREATE SCHEMA rag;
CREATE SCHEMA evaluation;

ALTER TABLE public.documents SET SCHEMA rag;
ALTER TABLE public.retrieval_eval_runs SET SCHEMA evaluation;
ALTER TABLE public.retrieval_eval_cases SET SCHEMA evaluation;

-- +goose Down
ALTER TABLE evaluation.retrieval_eval_cases SET SCHEMA public;
ALTER TABLE evaluation.retrieval_eval_runs SET SCHEMA public;
ALTER TABLE rag.documents SET SCHEMA public;

DROP SCHEMA evaluation;
DROP SCHEMA rag;
