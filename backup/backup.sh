#!/bin/sh
# Puts the database, the accounts and all photos into the private bucket, once a day. The bucket
# deletes them after 30 days, and Google a week later, so what people delete does not stay in backups.
set -eu
day=$(date -u +%Y-%m-%d-%H%M%S)
dir=$(mktemp -d)
cd "$dir"

# "auth" has the accounts and passwords (hashed), "storage" the list of photos.
pg_dump --format=custom --schema=public --schema=auth --schema=storage --file=database.dump

# A backup that cannot be read, or leaves tables out, must count as failed.
pg_restore --list database.dump > list
for table in "public users" "public expenses" "public expense_splits" "public group_members" "auth users"; do
  grep -q "TABLE DATA $table " list || { echo "MISSING $table"; exit 1; }
done

# The videos are in the code already.
psql -XtA -F "$(printf '\t')" -c "select bucket_id, name from storage.objects where bucket_id <> 'film' order by 1, 2" > files
while IFS="$(printf '\t')" read -r bucket name; do
  mkdir -p "photos/$bucket/$(dirname "$name")"
  path=$(printf %s "$name" | jq -sRr 'split("/") | map(@uri) | join("/")')
  curl -sSf --retry 3 -H "Authorization: Bearer $SUPABASE_SERVICE_ROLE_KEY" -H "apikey: $SUPABASE_SERVICE_ROLE_KEY" \
    -o "photos/$bucket/$name" "$SUPABASE_URL/storage/v1/object/$bucket/$path"
done < files
mkdir -p photos
tar -cf photos.tar photos

token=$(curl -sSf -H 'Metadata-Flavor: Google' http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token | jq -r .access_token)
for file in photos.tar database.dump; do
  curl -sSf --retry 3 -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/octet-stream' -T "$file" \
    "https://storage.googleapis.com/upload/storage/v1/b/$BACKUP_BUCKET/o?uploadType=media&ifGenerationMatch=0&name=$day/$file" > answer
  [ "$(jq -r .size answer)" = "$(stat -c %s "$file")" ] || { echo "UPLOAD OF $file INCOMPLETE"; exit 1; }
done
echo "backup $day: database $(stat -c %s database.dump) bytes, $(wc -l < files) photos, $(stat -c %s photos.tar) bytes"
