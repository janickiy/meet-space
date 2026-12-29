-- Direct chat, group and call creation all rely on the same default. Do not
-- rewrite existing conversations or their history. The first sender creates
-- an MLS session once all members have enrolled a device.
ALTER TABLE conversations ALTER COLUMN e2ee_enabled SET DEFAULT true;
