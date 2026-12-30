-- The uploaded file's name titles the image in its owner's media library.
ALTER TABLE image_owners ADD COLUMN filename text NOT NULL DEFAULT '';
