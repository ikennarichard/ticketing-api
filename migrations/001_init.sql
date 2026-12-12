CREATE TABLE events (
    id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name      text NOT NULL,
    starts_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE seats (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id uuid NOT NULL REFERENCES events (id),
    label    text NOT NULL,
    status   text NOT NULL DEFAULT 'available' CHECK (status IN ('available', 'held', 'booked')),
    version  int  NOT NULL DEFAULT 0,
    UNIQUE (event_id, label)
);

CREATE TABLE bookings (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seat_id    uuid NOT NULL UNIQUE REFERENCES seats (id),
    user_id    text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
