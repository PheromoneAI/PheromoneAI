-- 0007_seed_eval_templates.down: remove the 3 seeded builtin templates.
--
-- Only the builtin platform seeds are deleted; user/organization templates
-- (source != 'builtin') are preserved. Deleting by template_id is equivalent
-- here since these ids are reserved for the builtins.

DELETE FROM eval_templates WHERE template_id IN (
    'tpl-builtin-happy-path',
    'tpl-builtin-boundary',
    'tpl-builtin-retry'
);
