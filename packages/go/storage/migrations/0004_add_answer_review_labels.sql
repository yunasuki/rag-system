-- +goose Up
ALTER TABLE evaluation.retrieval_eval_cases
ADD COLUMN answer_review text
CHECK (answer_review IS NULL OR answer_review IN (
    'correct',
    'partially_supported',
    'unsupported',
    'citation_issue',
    'appropriate_abstention',
    'inappropriate_abstention',
    'skipped'
));

-- +goose Down
ALTER TABLE evaluation.retrieval_eval_cases
DROP COLUMN answer_review;
