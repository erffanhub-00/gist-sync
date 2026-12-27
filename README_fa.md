![Gist-Sync](assets/banner-jellykit.svg)

# gist-sync

> [English](README.md)

همه گیست‌های گیت‌هاب را از یک پوشه ریشه مدیریت کن. روت را به
gist-sync می‌دهی، خودش همه گیست‌های عمومی و مخفی حساب واردشده‌ات را
می‌گیرد، هرکدام را داخل پوشه خودش می‌آورد و هر وقت **Auto sync** را
بزنی، تغییرات محلی و سایت را سینک می‌کند.

## چطور کار می‌کند؟

یک مسیر را به‌عنوان **روت** انتخاب می‌کنی. هر پوشه مستقیم داخل روت،
یک گیست است؛ حتی گیست تک‌فایل هم پوشه خودش را دارد. اسم پوشه بخش
مشترک اسم فایل‌هاست و زبان هر فایل با پسوند مشخص می‌شود:

```text
gists/                         <- روتی که انتخاب می‌کنی
├─ useful-links/
│  ├─ useful-links-fa.md
│  └─ useful-links-en.md
└─ docker-guide/
   └─ docker-guide-fa.md
```

- یک فایل زبان یعنی گیست تک‌زبانه.
- هر دو فایل یعنی همان گیست، دوزبانه.
- برای اضافه‌کردن زبان جدید، فایل را با اسم درست داخل همان پوشه
  بگذار و سینک کن؛ به همان گیست اضافه می‌شود و گیست جدید ساخته نمی‌شود.
- فایل نباید مستقیم داخل روت باشد.
- اسم پوشه با حروف کوچک انگلیسی، عدد و خط تیره نوشته می‌شود.

درست:

```text
useful-links/useful-links-fa.md
useful-links/useful-links-en.md
```

نادرست:

```text
useful-links.md
useful-links/links-fa.md
useful-links/useful-links-FA.md
```

برنامه اسم درست را دقیق می‌گوید؛ حدس نمی‌زند و خودش فایل‌ها را تغییر
نام نمی‌دهد.

## پیش‌نیازها

- پایتون ۳٫۹ یا جدیدتر
- `git`
- گیت‌هاب CLI یا همان `gh`
- ورود به حساب گیت‌هاب با `gh`

ابزارها را برای سیستم خودت نصب کن:

```bash
# Arch Linux
sudo pacman -S github-cli git python

# Debian / Ubuntu
sudo apt install gh git python3

# Fedora
sudo dnf install gh git python3

# macOS
brew install gh git python
```

یک بار وارد شو و هویت گیت را تنظیم کن:

```bash
gh auth login
git config --global user.name "Your Name"
git config --global user.email "you@example.com"
```

برنامه توکن ذخیره نمی‌کند و از همان ورود `gh` استفاده می‌کند؛ برای
همین هم گیست‌های عمومی و هم مخفی حسابت را می‌بیند.

## شروع سریع

این ریپو را کلون کن:

```bash
git clone https://github.com/erffanhub-00/gist-sync.git
cd gist-sync
```

روت را به برنامه بده:

```bash
python3 gist_sync.py setup
```

مسیر روت را بنویس؛ مثلاً `~/gists` یا پوشه‌ای داخل والت آبسیدین.
وقتی پرسید همه گیست‌ها را بگیرد، Enter بزن. برنامه هر گیست گمشده را
داخل پوشه خودش در روت کلون می‌کند.

مسیر روت در `~/.config/gist-sync/config.json` ذخیره می‌شود و این کار
را فقط یک بار انجام می‌دهی.

## استفاده روزانه

فایل‌های گیست را در VS Code، آبسیدین یا هر ویرایشگری تغییر بده. هر
وقت خواستی سینک کنی، منو را باز کن:

```bash
python3 gist_sync.py
```

**Auto sync** را انتخاب کن. بدون سؤال اضافه شروع می‌کند و:

- گیست‌هایی را که روی گیت‌هاب هستند ولی در روت نیستند کلون می‌کند؛
- تغییرات محلی را کامیت و پوش می‌کند؛
- ویرایش‌های سایت گیت‌هاب را پول می‌کند؛
- پوشه‌های جدید و معتبر داخل روت را برای ساخت گیست پیشنهاد می‌دهد؛
- پوشه نامعتبر و فایل مستقیم داخل روت را با دلیل گزارش می‌کند؛
- تعارض دوطرفه را دست‌نخورده می‌گذارد تا خودت حلش کنی.

همین جریان را بدون منو هم می‌توانی اجرا کنی:

```bash
python3 gist_sync.py auto
```

## ساخت گیست جدید

داخل روت، پوشه و فایل زبان را بساز:

```text
gists/
└─ useful-links/
   └─ useful-links-fa.md
```

بعد از منو **Create new gist** را انتخاب کن، یا در ترمینال بزن:

```bash
python3 gist_sync.py create useful-links --desc "Useful links"
```

برای گیست مخفی:

```bash
python3 gist_sync.py create useful-links --secret
```

بعداً برای دوزبانه‌کردنش، فایل زبان دیگر را داخل همان پوشه بگذار:

```text
useful-links/useful-links-en.md
```

بعد **Auto sync** را بزن؛ فایل انگلیسی به همان گیست اضافه می‌شود.

## منو

با `python3 gist_sync.py` منو باز می‌شود و با کلیدهای جهت‌دار حرکت
می‌کنی:

| گزینه | کار |
|---|---|
| Auto sync | گرفتن گیست‌های گمشده و سینک همه تغییرات |
| Create new gist | ساخت گیست از پوشه جدید و معتبر داخل روت |
| Delete a gist | انتخاب از فهرست تازه گیت‌هاب و حذف بعد از تأیید |
| List all gists | نمایش گیست‌های عمومی و مخفی |
| Clone all gists | کلون‌کردن همه گیست‌های گمشده داخل روت |
| Status | وضعیت، زبان‌ها، تغییرات و خطاهای نام‌گذاری |
| Sync all | پول، کامیت و پوش پوشه‌های وصل‌شده |
| About Me | لینک‌های سازنده |
| Change root folder | انتخاب روت دیگر و گرفتن گیست‌ها داخل آن |
| Exit | بستن منو |

## دستورها

| دستور | کار |
|---|---|
| `python3 gist_sync.py` | بازکردن منوی کلیدجهتی |
| `python3 gist_sync.py auto` | گرفتن گیست‌های گمشده و سینک همه تغییرات |
| `python3 gist_sync.py setup [root]` | انتخاب یا تغییر روت |
| `python3 gist_sync.py list` | فهرست گیست‌های عمومی و مخفی |
| `python3 gist_sync.py clone` | کلون‌کردن گیست‌های گمشده داخل روت |
| `python3 gist_sync.py status` | وضعیت و خطاهای نام‌گذاری |
| `python3 gist_sync.py sync` | سینک پوشه‌های وصل‌شده |
| `python3 gist_sync.py create <folder>` | ساخت گیست از پوشه داخل روت |
| `python3 gist_sync.py --root <path> status` | استفاده از روت دیگر برای یک اجرا |
| `python3 gist_sync.py --version` | نمایش نسخه |

خروجی ترمینال انگلیسی است تا در همه ترمینال‌ها درست نمایش داده شود.

## امنیت تغییرات

- پوش ناموفق، کامیت را پوش‌نشده نگه می‌دارد و سینک بعدی دوباره تلاش
  می‌کند.
- ویرایش سایت فقط وقتی پول می‌شود که فست‌فوروارد تمیز باشد.
- اگر گیست هم محلی و هم روی گیت‌هاب تغییر کرده باشد، برنامه برای آن
  گیست می‌ایستد و حدسی ادغام نمی‌کند.
- فایل‌های مشکوک به سکرت و محتوای واضح توکن، پیش از ساخت یا سینک رد
  می‌شوند.
- پوشه گیست سیم‌لینک دنبال نمی‌شود.
- حذف از فهرست تازه گیت‌هاب انجام می‌شود، پیش‌فرضش «نه» است و پوشه
  محلی فقط وقتی حذف می‌شود که ریموتش ثابت کند مال همان گیست است.

## رفع مشکل

**`gh` وارد نشده است**

`gh auth login` را اجرا کن و دوباره تلاش کن.

**گیت نمی‌داند تو کی هستی**

`user.name` و `user.email` را مثل بخش پیش‌نیازها تنظیم کن.

**پوشه گیست نامعتبر است**

مطمئن شو پوشه مستقیم داخل روت است و فقط
`<folder>-fa.md` و/یا `<folder>-en.md` دارد؛ فایل اضافه یا زیرپوشه
نباید داشته باشد.

**فایل، جابه‌جا گزارش شده است**

آن را داخل پوشه گیست خودش در روت ببر و اسم استاندارد زبان را به آن بده.

**هم اینجا و هم روی گیت‌هاب تغییر کرده است**

پوشه همان گیست را باز کن، اختلاف را خودت حل کن و دوباره
**Auto sync** را بزن. برنامه هیچ طرفی را بازنویسی نمی‌کند.

**روت دیگری می‌خواهم**

دوباره `python3 gist_sync.py setup` را اجرا کن، یا برای یک دستور از
`--root <path>` استفاده کن.

## توسعه

برنامه فقط از کتابخانه استاندارد پایتون استفاده می‌کند.

```bash
python3 -m compileall gist_sync.py gist_sync
python3 -m unittest discover -s tests -v
```

تست‌ها با `gh` تقلبی و ریموت‌های محلی اجرا می‌شوند و به شبکه یا
حساب واقعی گیت‌هاب دست نمی‌زنند.

## لایسنس

MIT. فایل [LICENSE](LICENSE) را ببین.

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
