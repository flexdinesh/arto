---
owner: platform
service: billing-api
regions: [us-east-1, eu-west-1]
---

## Before you start

- [x] Confirm on-call coverage.
- [ ] Pause the queue workers.

> [!WARNING]
> Let active jobs finish before applying the database migration.

## Region order

| Region | Window (UTC) | Replicas |
| --- | ---: | ---: |
| `us-east-1` | 02:00 | 6 |
| `eu-west-1` | 03:00 | 4 |

```sh
deploy billing-api --region us-east-1 --dry-run
```

> [!TIP]
> Run the command with `--dry-run` to check the target region.
