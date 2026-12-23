# Wapit

Wapit menangkap pesan WhatsApp yang dikirim aplikasi lewat [goWA](https://github.com/aldinokemal/go-whatsapp-web-multidevice), seperti Mailpit untuk email. Wapit menjawab seperti API goWA v10.7.0, tetapi tidak pernah terhubung ke WhatsApp.

- Percakapan tampil langsung seperti di WhatsApp Web, lengkap dengan format teks dan lampiran.
- Scan QR disimulasikan dengan satu klik, tanpa HP.
- Pengiriman bisa dibuat gagal: 401, 500, nomor ter-logout, timeout, atau lambat.
- Anda bisa membalas sebagai pelanggan dan menandai pesan dibaca. Aplikasi menerima webhook dengan format goWA.

> Wapit hanya untuk development. Halamannya tidak memakai login, jadi jangan membukanya ke internet.

## Menjalankan

Dengan Docker:

```bash
docker run --rm -p 127.0.0.1:3030:3030 -v wapit:/data yuspynoza/wapit
```

Buka <http://localhost:3030>, lalu arahkan aplikasi ke alamat yang sama sebagai server goWA. Saat aplikasi meminta scan QR, buka halaman **Device** dan klik **Simulasikan scan**.

### Docker Compose

Simpan sebagai `compose.yaml`, atau pakai [file di repo ini](compose.yaml), lalu jalankan `docker compose up -d`:

```yaml
services:
  wapit:
    image: yuspynoza/wapit:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:3030:3030"
    environment:
      APP_BASIC_AUTH: ${APP_BASIC_AUTH:-}
      WHATSAPP_WEBHOOK: ${WHATSAPP_WEBHOOK:-}
      WHATSAPP_WEBHOOK_SECRET: ${WHATSAPP_WEBHOOK_SECRET:-}
    extra_hosts:
      - "host.docker.internal:host-gateway"
    volumes:
      - wapit:/data

volumes:
  wapit:
```

Nilai `${...}` dibaca dari file `.env` di folder yang sama.

### Alamat aplikasi dan webhook

Dari dalam Docker, `localhost` pada `WHATSAPP_WEBHOOK` berarti container itu sendiri.

| Letak aplikasi | Server goWA | `WHATSAPP_WEBHOOK` |
|---|---|---|
| Di komputer Anda | `http://localhost:3030` | `http://host.docker.internal:PORT/...` |
| Service di Compose yang sama | `http://wapit:3030` | `http://NAMA_SERVICE:PORT/...` |

`compose.yaml` sudah mengatur `host.docker.internal`. Untuk `docker run` di Linux, tambahkan `--add-host=host.docker.internal:host-gateway`.

### Dari kode

Perlu Go 1.27 dan Node.js 24.

```bash
make build
./bin/wapit
```

## Konfigurasi

Semua lewat environment variable. Nama yang sama dengan goWA punya arti yang sama.

| Nama | Default | Fungsi |
|---|---|---|
| `APP_HOST` | `127.0.0.1` | Alamat yang didengarkan (`0.0.0.0` di image Docker) |
| `APP_PORT` | `3030` | Port |
| `APP_BASIC_AUTH` | kosong | `user:pass`, pisahkan dengan koma jika lebih dari satu. Kosong berarti semua request diterima |
| `WHATSAPP_WEBHOOK` | kosong | URL webhook, pisahkan dengan koma jika lebih dari satu |
| `WHATSAPP_WEBHOOK_SECRET` | acak | Kunci tanda tangan webhook |
| `WHATSAPP_WEBHOOK_EVENTS` | semua | Misalnya `message,message.ack` |
| `WHATSAPP_WEBHOOK_MAX_ATTEMPTS` | `5` | Percobaan per webhook, termasuk yang pertama |
| `WHATSAPP_WEBHOOK_TIMEOUT` | `10s` | Batas waktu satu percobaan |
| `WAPIT_DB` | `./data/wapit.db` | File SQLite. Lampiran disimpan di folder `media` di sebelahnya |
| `WAPIT_MAX_MESSAGES` | `500` | Pesan terlama dihapus setelah jumlah ini. `0` menyimpan semuanya |
| `WAPIT_AUTO_PAIR` | mati | Misalnya `3s`: nomor terpasang sendiri setelah QR diminta |
| `WAPIT_AUTO_ACK` | mati | `delivered` atau `read` untuk setiap pesan terkirim |

## Yang didukung

| Bagian | Endpoint |
|---|---|
| Device | `/devices`, `/devices/{id}`, dan `login`, `logout`, `reconnect`, `status`, `webhook` di bawahnya |
| Grup | `/user/my/groups`, `/group`, `/group/info`, `/group/participants` (`remove`, `promote`, `demote`), `/group/name`, `/group/topic`, `/group/leave`, `/group/invite-link`, `/group/join-with-link` |
| Kirim | `/send/message`, `image`, `file`, `video`, `audio`, `sticker`, `link`, `location`, `contact` |
| Lainnya | `/health`, `/app/info`, `/statics/...` |
| Webhook | `message`, `message.ack`, `device.paired`, `device.connected`, `device.logged_out`, `group.participants` |

Endpoint goWA lain dan pesan terjadwal menjawab `501 NOT_SUPPORTED_BY_WAPIT`, dan tercatat di halaman **Request**.

Perbedaan dengan goWA asli:

- Media dari URL (`image_url` dan sejenisnya) hanya dicatat. Wapit tidak mengunduhnya, jadi URL yang rusak tetap diterima.
- Semua nomor dengan format yang benar dianggap terdaftar di WhatsApp.
- Simulasi error hanya berlaku untuk pengiriman pesan, bukan untuk endpoint device.

## Pengembangan

```bash
make dev    # server di port 3030, halaman dengan hot reload di port 5174
make test
```

## Lisensi

[MIT](LICENSE)
