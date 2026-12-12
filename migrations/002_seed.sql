INSERT INTO events (id, name) VALUES ('00000000-0000-0000-0000-0000000000e1', 'Demo Concert');

INSERT INTO seats (event_id, label)
SELECT '00000000-0000-0000-0000-0000000000e1', label
FROM unnest(ARRAY['A1', 'A2', 'A3', 'B1', 'B2', 'B3']) AS label;
