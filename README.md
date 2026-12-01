# Transport backend

## Deploy on Render

The repository-root `render.yaml` defines a Go web service rooted at
`transport_backend`. Create a Render Blueprint from the repository root.
The web service uses Render's free plan; it may sleep when idle. A PostgreSQL
database is not provisioned by this Blueprint, so create one in the same region
and set `DATABASE_URL` in the service to its internal connection URL.

Set `RESEND_API_KEY` and `RESEND_FROM_EMAIL` in the Render dashboard; both are
required for the service to start. Render generates `JWT_SECRET` from the
Blueprint. For a Flutter web client, set `CORS_ALLOWED_ORIGINS` to its exact
origin (comma-separated if there is more than one). Native mobile clients do
not use browser CORS.

Apply the Goose migrations once before using the API. From this directory, with
Goose installed and your local `DATABASE_URL` temporarily set to the database's
external connection URL, run the command below. Keep the Render service's
`DATABASE_URL` set to the internal connection URL.

```sh
goose -dir migrations postgres "$DATABASE_URL" up
```

Migrations are not run automatically during deploys. After deployment, the
health endpoint is `/` and Swagger UI is `/swagger/index.html`.

## Swagger

Start the server and open `/swagger/index.html`. Click **Authorize** and paste
the access token to try protected endpoints; Swagger adds the `Bearer` prefix.
Entering `Bearer <access_token>` also works. Public endpoints do not
require a token; role and ownership checks still apply to protected endpoints.
API groups are expanded to show endpoints by default; click an endpoint to see
its details and request body.
After changing handler annotations, regenerate the OpenAPI files with
`swag init -g main.go --parseInternal` using swag v1.16.4. Install that
generator with `go install github.com/swaggo/swag/cmd/swag@v1.16.4` if needed.

## Authentication

All paths below are under `/api/v1`. Send JSON with `Content-Type: application/json`.
Protected endpoints require `Authorization: Bearer <access_token>`. Set
`JWT_SECRET` to a strong secret. `JWT_ACCESS_EXPIRATION_MINUTES` defaults to 15;
`JWT_REFRESH_EXPIRATION_DAYS` defaults to 30.

| Method | Path | Body | Access |
| --- | --- | --- | --- |
| POST | `/register` | `first_name`, `last_name`, `email`, `password`; optional `phone_number`, `gender`, `nationality` | Public; creates local passengers only |
| POST | `/login` | `email`, `password`, `user_type` (`passenger` or `staff`) | Public |
| POST | `/refresh` | `refresh_token` | Public; rotates the token |
| POST | `/logout` | `refresh_token` | Authenticated; revokes that user's token |
| GET | `/me` | None | Authenticated |
| PUT | `/me` | `first_name`, `last_name`; optional `phone_number`; passengers may also send `gender`, `nationality`, `profile_image` | Authenticated |
| PATCH | `/change-password` | `current_password`, `new_password` | Authenticated local accounts |
| POST | `/forgot-password` | `email`, `user_type` | Public |
| POST | `/verify-reset-otp` | `email`, `user_type`, `otp` | Public |
| POST | `/reset-password` | `reset_token`, `new_password` | Public |

Gender values are `MALE`, `FEMALE`, and `OTHER`. Passwords must be at least
8 characters and at most 72 bytes. Registration and login return `data.user`
and `data.tokens`; the latter contains `access_token`, `refresh_token`,
`token_type` and `expires_in` (seconds). Refresh returns a new token pair.
Store the refresh token securely and replace it after every refresh. Reuse of
a revoked refresh token revokes all refresh tokens for the account.
Changing or resetting a password revokes all refresh tokens and outstanding
reset tokens. Existing access tokens remain valid until expiry, unless the
account is disabled or deleted. Google-only passengers cannot use password
login, password change, or password reset.

### Password reset with email OTP

Apply Goose migration `00005_password_reset_otps.sql` after the earlier
migrations before starting the updated backend. Stop all old backend instances
before applying it; otherwise they could issue old reset-link tokens after the
migration. PostgreSQL must provide
`gen_random_uuid()` (built in since PostgreSQL 13). The migration invalidates
any outstanding old reset-link tokens. Run the migration using your normal
Goose deployment process; the server does not apply it automatically. If you
manage migrations manually, execute only the SQL between `-- +goose Up` and
`-- +goose Down`, and update your migration tracking as appropriate.

Set `RESEND_API_KEY` and `RESEND_FROM_EMAIL` in `.env`. The existing
`RESEND_FROM` setting remains supported if `RESEND_FROM_EMAIL` is unset.
The sender can include a display name, such as
`Transport Booking <notifications@example.com>`. `PASSWORD_RESET_URL` is
no longer required.
Resend's `onboarding@resend.dev` sender is for testing and can normally send
only to your Resend account email; verify a sending domain to email customers.

1. `POST /api/v1/forgot-password`:
   `{"email":"user@example.com","user_type":"passenger"}`. Use `staff`
   for ADMIN, STAFF, or DRIVER accounts. A generic response is returned
   regardless of whether an eligible account exists; it does not confirm
   email delivery.
2. `POST /api/v1/verify-reset-otp`:
   `{"email":"user@example.com","user_type":"passenger","otp":"012345"}`.
   The code is a string to preserve leading zeroes. A successful response
   includes `data.reset_token` and `data.expires_in` (600 seconds).
3. `POST /api/v1/reset-password`:
   `{"reset_token":"<token from step 2>","new_password":"NewPassword123"}`.

Codes expire after five minutes, permit at most five incorrect attempts, and
can be verified only once. A new code may be requested once per email and
user type per 60 seconds across backend instances. Reset tokens expire after
10 minutes and can be used once. Issuing a new code invalidates previous
codes and reset tokens. Password changes, admin resets, staff suspensions and
email changes invalidate pending reset credentials.
Code hashes are keyed with `JWT_SECRET`; use a strong, private secret shared
by all instances. Rotating it invalidates pending codes. The database retains
hashed request keys for cooldown enforcement; operators should periodically
delete old entries from `password_reset_otp_requests` (for example, rows older
than one day). Never log or share OTPs or reset tokens.

Delivery is asynchronous; provider failures are logged on the server. Apply
additional per-IP and global rate limits at the deployment gateway, especially
to login, refresh, forgot-password, and OTP verification, to limit abuse and
database growth.

## Passenger management

`GET /api/v1/passengers`, `POST /api/v1/passenger`,
`PUT /api/v1/passenger/:id`, and `DELETE /api/v1/passenger/:id` require an
authenticated staff member with the `ADMIN` role. The list is ordered newest
first; `page` and `per_page` default to 1 and 10, with `per_page` capped at 100.

## Staff and drivers

Apply migration `00002_staff_auth_version.sql` before starting this version.
Staff management requires ADMIN; driver endpoints require STAFF or ADMIN.
All requests use the same bearer authentication described above.
If the database uses a transaction pooler and reports prepared-statement
conflicts, set `DB_PREFER_SIMPLE_PROTOCOL=true` in `.env` and restart the
backend. The default is `false`.

| Method | Path | Request |
| --- | --- | --- |
| GET | `/staff` | Optional `role` (STAFF, DRIVER, ADMIN), `status` (active, suspended, inactive), `page`, `per_page` |
| GET | `/staff/:id` | Staff detail |
| POST | `/staff` | `first_name`, `last_name`, `email`, `password`, `role` (STAFF or DRIVER), optional `phone_number`; DRIVER also requires `license_number` and `license_expiry` (YYYY-MM-DD) |
| PUT | `/staff/:id` | Any of `first_name`, `last_name`, `email`, `phone_number`, `role` (STAFF, DRIVER, ADMIN), `license_number`, `license_expiry` |
| PATCH | `/staff/:id/status` | `status`: `active` or `suspended` |
| POST | `/staff/:id/reset-password` | `new_password` |
| GET | `/drivers` | Optional availability `status` (available, on_trip, off_duty), `page`, `per_page` |
| GET | `/drivers/:id` | Driver detail and paginated trip history; optional `page`, `per_page` |

Driver IDs are staff IDs. List responses use `data` and pagination `meta`;
driver detail returns `data.driver`, `data.trips`, and `data.trip_meta`.
Driver lists include suspended accounts; check both account `status` and
`driver_status` when selecting an available driver. Changing a driver to
another role preserves the driver record and trip history, but excludes it from
driver endpoints. Assigning DRIVER for the first time requires license details.

Suspension and admin password resets revoke refresh tokens, invalidate reset
tokens, and immediately invalidate existing staff access tokens. After a
password reset, communicate the new password securely; it is not emailed.
For PostgreSQL integration tests, set `TEST_DATABASE_URL` to a test database
and run `go test ./handlers`; tests create temporary tables in that connection.

## Roles and permissions

These endpoints require an authenticated ADMIN and use the `/api/v1` prefix.

| Method | Path | Description |
| --- | --- | --- |
| GET | `/roles` | List ADMIN, STAFF, and DRIVER roles |
| GET | `/roles/:id/permissions` | List permissions assigned to a staff role |
| PUT | `/roles/:id/permissions` | Replace all assignments with `{"permission_ids":[1,2]}`; use `[]` to remove all |
| GET | `/permissions` | List permissions grouped by module in `data`, keyed by module name |

Permission IDs must exist and be unique; invalid requests leave existing
assignments unchanged. PASSENGER and other roles cannot be managed here.
Permissions are read directly from the database, so no cache reload is needed.
Current route authorization checks roles, not the permission assignments; these
endpoints do not change which roles can access existing routes.

## Vehicles and seats

Paths use the `/api/v1` prefix. STAFF and ADMIN can read; only ADMIN can modify.
Class and status inputs accept uppercase or lowercase; responses use lowercase.

| Method | Path | Request |
| --- | --- | --- |
| GET | `/vehicle-types` | List vehicle types |
| POST | `/vehicle-types` | `type_name`, optional `description` |
| PUT | `/vehicle-types/:id` | `type_name` and/or `description` |
| DELETE | `/vehicle-types/:id` | Rejected if vehicles use the type |
| GET | `/vehicles` | Optional `status`, `class`, `vehicle_type_id`, `page`, `per_page` |
| GET | `/vehicles/:id` | Vehicle details including `facilities` |
| POST | `/vehicles` | `vehicle_type_id`, `license_plate`, `seat_capacity`; optional `vehicle_class`, `facilities`, `image` |
| PUT | `/vehicles/:id` | Any of the vehicle creation fields |
| PATCH | `/vehicles/:id/status` | `status`: AVAILABLE, MAINTENANCE, or RETIRED |
| GET | `/vehicles/:id/seats` | Ordered seat layout |
| POST | `/vehicles/:id/seats/generate` | `rows`, `columns`; only for an empty layout |
| PUT | `/vehicles/:id/seats` | `{"seats":[{"seat_number":"1A","seat_row":1,"seat_column":1}]}`; `[]` clears the layout |
| DELETE | `/vehicles/:id/seats/:seatId` | Delete one seat belonging to the vehicle |

Facilities are an array of strings, for example `["WiFi","AC"]`. The default
class is `normal` and the default status is `available`. List filtering also
supports the existing `on_trip` status. `seat_capacity` is a maximum, from 1
to 10,000; creating a vehicle does not create seats. Generated seats use names
such as `1A`, `1B`, and `2A`, continuing after Z as AA, AB, etc. A layout may
have fewer seats than its capacity, but cannot exceed it.

Generation, replacement, and deletion are rejected while the vehicle has
upcoming non-cancelled trips or trips in boarding/ongoing status. Seats
referenced by any trip cannot be removed or changed, including for past trips.
Replacement preserves IDs for seats whose number and position are unchanged.
These operations lock the vehicle row; trip-creation or rescheduling code must
also lock that row before checking or changing a vehicle's schedule and layout.
Type names and license plates are unique according to the database's
case-sensitive constraints.

## Locations, routes, and stops

Apply migration `00003_location_address.sql` before using location endpoints.
Paths use the `/api/v1` prefix. Reads are public; writes require ADMIN.

| Method | Path | Request |
| --- | --- | --- |
| GET | `/locations` | All locations ordered by name |
| POST | `/locations` | `name`, `latitude`, `longitude`; optional `name_km`, `address` |
| PUT | `/locations/:id` | Any location fields above |
| DELETE | `/locations/:id` | Rejected when any route uses the location |
| GET | `/routes` | Active routes; optional `origin_id`, `destination_id`, `origin`, `destination`, `page`, `per_page` |
| GET | `/routes/:id` | Active route and ordered stops in `data.route` and `data.stops` |
| POST | `/routes` | `origin_id`, `destination_id`, `distance_km`, `estimated_duration_minutes` |
| PUT | `/routes/:id` | Any route fields above |
| PATCH | `/routes/:id/status` | `status`: ACTIVE or INACTIVE |
| GET | `/routes/:id/stops` | Active route's stops ordered by `stop_order` |
| POST | `/routes/:id/stops` | `stop_name`, `stop_order`, `arrival_offset_minutes`; optional `address`, `latitude`, `longitude`, `google_place_id` |
| PUT | `/routes/:id/stops/:stopId` | Any stop fields above |
| DELETE | `/routes/:id/stops/:stopId` | Rejected if any booking references the stop |

Coordinates must be within latitude -90 to 90 and longitude -180 to 180.
Distance is positive with at most two decimal places. Duration is a positive
integer number of minutes; stop offset is a non-negative integer number of
minutes. Responses can contain fractional minutes for older interval values.
Origin and destination must be different, and each stop's positive order must
be unique within its route; a conflict does not shift other stops. Route names
in the `origin` and `destination` filters match either English or Khmer
location names. Inactive routes and their stops are hidden from public reads.

## Trips

Paths use the `/api/v1` prefix. Search, detail, and seat maps are public;
trip management requires STAFF or ADMIN for reads and ADMIN for writes.

| Method | Path | Request |
| --- | --- | --- |
| GET | `/trips/search` | Required `origin_id`, `destination_id`, `date` (YYYY-MM-DD), `passengers`; optional `page`, `per_page` |
| GET | `/trips/:id` | Trip, route, ordered stops, and vehicle including facilities |
| GET | `/trips/:id/seats` | Ordered seat map with AVAILABLE, HELD, or SOLD |
| GET | `/trips` | Optional `date`, `route_id`, `vehicle_id`, `driver_id`, `status`, `page`, `per_page` |
| POST | `/trips` | `route_id`, `vehicle_id`, `driver_id`, `departure_datetime` (RFC 3339), `ticket_price`; optional `discount_percent` |
| PUT | `/trips/:id` | Any of `departure_datetime`, `vehicle_id`, `driver_id`, `ticket_price`, `discount_percent` |
| PATCH | `/trips/:id/cancel` | Optional `reason` |

Search dates use `Asia/Phnom_Penh`. Search returns future scheduled trips on
active routes with enough available seats, their final price, and vehicle class.
Expired holds are displayed and counted as available without modifying stored
hold records, except seats linked to an unexpired booking or a booking with
unreconciled payments. Arrival is calculated from the route duration when
creating a trip or changing departure. New trips require an available vehicle with seats
and an active DRIVER account; overlapping non-cancelled, non-completed trips
are rejected for either resource. Vehicle and driver rows are locked during
schedule checks; future scheduling code must follow the same locking protocol.
Seat records are created transactionally. A vehicle change requires no bookings
or active holds and regenerates the trip seat map. Price changes do not change
existing bookings. Only future scheduled trips can be edited.

## Seat holds

Authenticated passengers can use `POST /api/v1/trips/:id/seats/hold` with
`{"seat_ids":[1,2]}` to hold all requested vehicle seat IDs atomically.
The response includes `seat_ids` and `expires_at`. Holds last 10 minutes or
until departure, whichever is earlier. Only future scheduled trips are
bookable. An already-held seat cannot be held again until it expires.
`DELETE /api/v1/trips/:id/seats/hold` releases the passenger's holds and
returns the number released; seats linked to active bookings are not released
or reallocated until those bookings are reconciled. The trip row is locked to
serialize holds with trip updates and cancellation.

Trip cancellation is allowed for scheduled or boarding trips. It atomically cancels
pending/confirmed bookings, deactivates booking seats, and creates in-app
notifications. It **does not process real refunds**: cancellation returns
`REFUND_INTEGRATION_REQUIRED` if payments are pending, paid, partially refunded,
or otherwise unreconciled. It returns `GUEST_NOTIFICATION_REQUIRED` for an
affected booking without a registered passenger. Configure real integrations
before supporting those cases. Completed bookings also block cancellation;
already-cancelled trips return success without repeating notifications.

## Bookings

Apply migration `00004_booking_seat_check_in.sql` before using booking detail
or check-in. All paths use `/api/v1` and require bearer authentication.

| Method | Path | Access and request |
| --- | --- | --- |
| POST | `/bookings` | Passenger: `trip_id`, `seat_ids`, `boarding_stop_id`, `dropoff_stop_id` |
| GET | `/bookings/my` | Passenger: optional `status`, `page`, `per_page` |
| GET | `/bookings/:id` | Owner, STAFF or ADMIN: booking and seat details |
| POST | `/bookings/:id/cancel` | Owner, STAFF or ADMIN: optional `reason` |
| GET | `/bookings` | STAFF or ADMIN: optional `trip_id`, `date`, `status`, `booking_code`, `page`, `per_page` |
| POST | `/bookings/check-in` | STAFF, ADMIN or assigned DRIVER: `booking_code` |
| GET | `/payment-methods` | Authenticated: list enabled methods |

Create a hold first. Booking creation verifies ownership and expiry of all
selected seats, requires stops in route order, and calculates the amount from
the trip's current final price. The booking expires at the earliest selected
hold deadline; attaching seats does not extend their holds. Expired bookings
without payments are shown as expired and are reconciled before seats are held
again. Bookings with payments remain unavailable until provider reconciliation.
The staff `date` filter refers to the trip's departure date in Cambodia.

Cancellation requires at least 24 hours before departure and releases seats
only when there is no unreconciled payment. Paid and pending payments block
cancellation with `REFUND_INTEGRATION_REQUIRED`; no refund is simulated.
Check-in accepts the booking code and checks in all active seats together;
only confirmed bookings can be checked in. Repeated check-in is rejected.

**PayWay payment, refunds, cash counter bookings, QR generation, and invoices
are not implemented yet.** Creating a booking does not collect payment or
confirm it; do not use this flow for paying customers until those integrations
are completed. Manual cash refunds are not yet supported.

## Driver trips

Apply migration `00004_booking_seat_check_in.sql` before using the passenger
manifest. These `/api/v1` endpoints require an authenticated DRIVER and only
expose trips assigned to that driver.

| Method | Path | Description |
| --- | --- | --- |
| GET | `/driver/trips` | Today's and upcoming trips; optional `date` (YYYY-MM-DD), `page`, `per_page` |
| GET | `/driver/trips/:id/passengers` | Confirmed bookings with boarding/drop-off stops and active seats |
| POST | `/driver/trips/:id/start` | Start a scheduled or boarding trip |
| POST | `/driver/trips/:id/complete` | Complete an ongoing trip |

Dates use `Asia/Phnom_Penh`. Each manifest seat includes `checked_in` and
`checked_in_at`; a null timestamp means not checked in. Use the booking
check-in endpoint described above to check in the assigned trip's passengers.

Starting sets the existing trip status `ongoing` and marks the driver and
vehicle `on_trip`. The driver and vehicle must be available and cannot already
be on another ongoing trip. Completing sets the trip to `completed` and
restores each resource to `available` only if its status is still `on_trip`
and no other ongoing trip uses it. Manual off-duty or maintenance changes are
preserved.
