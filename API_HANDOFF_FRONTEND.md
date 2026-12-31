# HealMata — Backend API Documentation (For Frontend / React Native)

> **Tài liệu Hướng dẫn Tích hợp & Kiểm thử API (Flow 01: Auth & Flow 02: Medication)**  
> **Backend Environment:** Live Render Production  
> **Base URL:** `https://healthmata-api.onrender.com/api/v1`  
> **Author:** Backend Team  
> **Target:** Mobile App (iOS / Android React Native) & Web Frontend  

---

# PHẦN 1: FLOW 01 — XÁC THỰC VÀ TÀI KHOẢN (AUTH MODULE)
*(Đối chiếu Prototype Flow 01: HM-SCR-02)*  

---

## 1. Thông tin Chung & Môi trường

| Mục | Thông tin |
| :--- | :--- |
| **Live Base URL** | `https://healthmata-api.onrender.com/api/v1` |
| **Content-Type** | `application/json` (cho toàn bộ request có body) |
| **Authentication Header** | `Authorization: Bearer <access_token>` (dành cho API yêu cầu xác thực) |
| **Tracking Header (Khuyên dùng)** | `X-Correlation-ID: <UUID>` (Client tự sinh hoặc nhận từ response của server để truy vết lỗi) |
| **CORS Policy** | **Đã kích hoạt cho mọi nguồn (`*`)** để phục vụ test đa nền tảng (Web Browser, React Native Web, Mobile Simulator). Hỗ trợ đầy đủ Preflight `OPTIONS` (trả về `204 No Content`). Khi lên production chính thức sẽ khóa lại theo domain frontend cụ thể. |
| **Chính sách lưu Token** | Mobile **bắt buộc** lưu `access_token` và `refresh_token` trong **Secure Storage** (iOS Keychain / Android EncryptedSharedPreferences). Tuyệt đối không lưu plaintext trong `AsyncStorage`. |

> [!NOTE] **Lưu ý Hiện tượng "Cold Start" (Render Cloud Free/Starter):**  
> Server backend trên Render sẽ tự động tạm "ngủ" (spin down) nếu không nhận được request nào trong vòng 15 phút. Khi Frontend gửi request đầu tiên sau thời gian ngủ, Render sẽ mất khoảng **30 – 50 giây** để khởi động lại container. Các request tiếp theo sẽ phản hồi tức thì (< 200ms). Vui lòng kiên nhẫn ở request đầu tiên!

---

## 2. Bộ Test Postman Collections có sẵn trong Repository

Trong thư mục [`/postman`](./postman) của mã nguồn backend đã có sẵn bộ Postman Collections, tích hợp sẵn script tự động lưu `authToken`, `refreshToken`, `profileId`, sinh `registeredEmail` và `Idempotency-Key`:

| Tên File Collection | Mô tả nội dung kiểm thử |
| :--- | :--- |
| `HealMata_Auth_Contract.postman_collection.json` | **Trọn bộ Flow 01 (9 thư mục, 33 test cases):** Health Check (`GET`/`HEAD`), Đăng ký Email (`s23`), Gửi/Xác nhận OTP Email (`s24`), Đăng nhập Email (`s02`), Google Sign-In (`s02`), Quên mật khẩu 2 bước OTP (`s25`), Check Session `GET /auth/session` & Restore Session (`sta01`), Link Google (`s26`), Profiles & Onboarding (`s03`/`s05`), Đăng xuất (`s19`). |
| `HealMata_Flow_02_Create_Medication_Schedule.postman_collection.json` | Flow 02: Tạo lịch uống thuốc mới (Daily, Weekdays, One-Time, Fallback Timezone) |
| `HealMata_Flow_02_Get_Medication_Schedule.postman_collection.json` | Flow 02: Lấy chi tiết lịch (Active, Stopped, Chặn rò rỉ dữ liệu chéo profile) |
| `HealMata_Flow_02_List_Medication_Schedules.postman_collection.json` | Flow 02: Lấy danh sách lịch thuốc có phân trang (`page`, `limit`) & lọc theo `status` |
| `HealMata_Flow_02_Update_Medication_Schedule.postman_collection.json` | Flow 02: Cập nhật thông tin lịch thuốc (Kiểm soát xung đột OCC & Idempotency) |
| `HealMata_Flow_02_Stop_Medication_Schedule.postman_collection.json` | Flow 02: Dừng lịch uống thuốc trong app (Popup HM-POP-04, bảo tồn lịch sử) |
| `HealMata_Flow_03_Dose_Events_And_Today.postman_collection.json` | **Flow 03 (`s04`, `s12`, `s13`) & Flow 09 (`s38`):** Lấy lịch Hôm nay, chi tiết lần dùng, ghi nhận Đã uống/Hiệu chỉnh, Idempotency retry/conflict, Lịch sử cursor & Tra kết quả Operation |
| `HealMata_Flow_04_08_Health_And_Reminders.postman_collection.json` | **Flow 04 (`s14`, `s15`, `s29`, `s30`, `s31`) & Flow 08 (Reminders & Devices):** Check-in VI/EN giữ tiến độ, câu hỏi điều kiện `severity`, số đo nhập tay + revision, phân tích `analysis` 30 ngày, đồng bộ tùy chọn nhắc & đăng ký thiết bị |
| `HealMata_Flow_12_AI_Reports.postman_collection.json` | **Flow 12 (`s32`, `s33`, `s34`, `s33-share`):** Tạo job báo cáo AI (`202 Accepted`), kiểm tra `end_date`/`scope`, danh sách job, chi tiết báo cáo VI/EN & tải file HTML A4 để xuất PDF |
| `HealMata_Flow_05_06_07_Family_Grants.postman_collection.json` | **Flow 05, 06, 07 (`s05`–`s09`, `s16`, `s17`, `QA-02A`):** Mời 2 bước (`PENDING` → `ACCEPTED` → `ACTIVATED`), xem hồ sơ được chia sẻ, `GET /today` lọc theo `shared_sections`, thu hẹp quyền `reduce`, thu hồi `revoke` & chặn ngay `403 ACCESS_DENIED` |
| `HealMata_Flow_10_11_Privacy_And_CareTasks.postman_collection.json` | **Flow 11 (`s40`–`s48`) & Flow 10 (`s21`–`s22`):** Tạo/nhận/hoàn tất việc chăm sóc, bảng gia đình `board`, nhắc phối hợp `s48`, xuất dữ liệu gốc `JSON` (`vi`/`en`) & xem tác động xóa tài khoản |

> [!TIP] **Cấu hình Collection Variables trong Postman (`HealMata_Auth_Contract`):**  
> - **`baseUrl`**: `https://healthmata-api.onrender.com` *(hoặc `http://localhost:8080` khi chạy local — **KHÔNG** thêm `/api/v1` vào biến này)*.  
> - **`apiPrefix`**: `/api/v1`  
> - **`authToken` / `refreshToken` / `profileId`**: Tự động được script lưu khi chạy `Email Sign-In (Happy Path)` hoặc `GET/POST Profiles`.  
> - **`otpCode`**: Sau khi chạy `Register Email` hoặc `Request Recovery OTP`, nhập mã OTP 6 số nhận từ email vào biến này để test bước `Confirm`.
> - **`googleIdToken`**: Dán Google ID Token thực từ mobile/web SDK để test `Social Sign-In` / `Link Google Provider`.
> - **Phân loại test trong `HealMata_Auth_Contract` (`33 requests`):** Có **29 requests** chạy hoàn toàn tự động qua Newman / Postman Runner; **4 requests** còn lại mang tính tương tác (cần điền `{{otpCode}}` từ hòm thư Brevo thật hoặc `{{googleIdToken}}` từ Google SDK): `Confirm Email Verification (Happy Path)`, `Step 2: Confirm Recovery (Happy Path)`, `Social Sign-In Google (Happy Path)` và `Link Google Provider (Happy Path)`.

---

## 3. Tài khoản Test có sẵn trên Render Database

Hệ thống đã nạp sẵn các tài khoản mẫu trong cơ sở dữ liệu để Frontend test ngay:

| Email | Mật khẩu | Trạng thái | Mục đích test |
| :--- | :--- | :---: | :--- |
| `test@example.com` | `CorrectPassword123!` | `active` | Tài khoản chính (`first_setup_completed: true`, có Profile A & B) test login, session check/restore, xung đột link |
| `other_user@example.com` | `CorrectPassword123!` | `active` | Tài khoản thứ 2 test chống chiếm đoạt chéo (`PROVIDER_ALREADY_LINKED`) |
| `disabled@example.com` | `CorrectPassword123!` | `disabled` | Test kịch bản tài khoản bị khóa (`403 ACCOUNT_DISABLED`) |

> [!NOTE] **Test đăng ký mới & nhận OTP thật qua Brevo:**  
> Email OTP hiện gửi qua **Brevo HTTPS API** (mã `6 chữ số`, hiệu lực `10 phút`, nhập sai tối đa `5 lần`, cooldown gửi lại `60 giây`). Khi test đăng ký mới (`first_setup_completed: false` để test màn `s03`) nhiều lần chỉ với 1 Gmail, FE có thể dùng Gmail `+tag` (ví dụ `yourname+test1@gmail.com`) — OTP vẫn về đúng hộp thư Gmail chính (nhớ kiểm tra thêm mục *Spam / Quảng cáo* nếu không thấy ở *Hộp thư đến*).

---

## 4. Khung Định dạng Response Chuẩn (Envelope Format)

### 4.1. Phản hồi Thành công (Success Envelope)
```json
{
  "success": true,
  "data": { ... },
  "message": "MESSAGE_CODE"
}
```

### 4.2. Phản hồi Thất bại (Error Envelope)
```json
{
  "success": false,
  "error": {
    "code": "ERROR_CODE",
    "message": "Mô tả lỗi dễ hiểu cho người dùng"
  }
}
```

---

## 5. Chi tiết các API Endpoints (Flow 01)

### 5.1. Health Check (Kiểm tra trạng thái Server)
- **Method:** `GET` hoặc `HEAD`
- **Routes:**
  - `https://healthmata-api.onrender.com/` (Root probe)
  - `https://healthmata-api.onrender.com/api/v1/auth/health`
- **Auth Required:** `No`
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "status": "ok"
    },
    "message": "AUTH_HEALTH_OK"
  }
  ```

---

### 5.2. Đăng nhập bằng Email & Mật khẩu (`s02`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/sign-in/email`
- **Auth Required:** `No`
- **Rate Limit:** `5 requests / 1 phút` theo IP
- **Headers:**
  - `Content-Type: application/json`
  - `X-Correlation-ID: <UUID>` *(tùy chọn)*
  - `Idempotency-Key: <UUID>` *(tùy chọn)*
- **Request Body:**
  ```json
  {
    "email": "test@example.com",
    "password": "CorrectPassword123!",
    "device_id": "optional-device-uuid",
    "platform": "android"
  }
  ```
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "session": {
        "access_token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
        "refresh_token": "9f83c18b76e27419842c26f04754a631bc25252873fe736b...",
        "token_type": "Bearer",
        "expires_in": 900
      },
      "user": {
        "id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "email": "test@example.com",
        "account_status": "active",
        "first_setup_completed": false
      }
    },
    "message": "SIGN_IN_SUCCESS"
  }
  ```
- **Quy tắc điều hướng Frontend (Navigation Rule):**
  - Nếu `first_setup_completed == false` $\rightarrow$ Điều hướng sang màn hình **Onboarding / Tạo hồ sơ (`s03`)** (`POST /api/v1/profiles`).
  - Nếu `first_setup_completed == true` $\rightarrow$ Điều hướng thẳng vào màn hình **Home / Today (`s04`)**.
- **Error Responses:**
  - **403 Tài khoản chưa xác minh OTP (`AUTH-03`):** Điều hướng sang màn `s24` và gọi `POST /auth/email-verifications` nếu cần gửi lại OTP.
    ```json
    {
      "success": false,
      "error": {
        "code": "EMAIL_VERIFICATION_REQUIRED",
        "message": "Please verify your email address before logging in."
      }
    }
    ```
  - **401 Sai email hoặc mật khẩu (Anti-Enumeration):**
    ```json
    {
      "success": false,
      "error": {
        "code": "INVALID_CREDENTIALS",
        "message": "Unable to log in. Check your details or try again."
      }
    }
    ```
  - **403 `ACCOUNT_DISABLED`**: Tài khoản bị khóa/xóa.
  - **400 `AUTH_VALIDATION_ERROR`**: Email sai định dạng (bao gồm cả dạng RFC `"Name <a@b.com>"`) hoặc thiếu trường bắt buộc.
  - **429 `RATE_LIMITED`**: Thử sai quá `5 lần/phút` (đọc header `Retry-After`).

---

### 5.3. Đăng nhập qua Google (Social Sign-In — `s02`)
Client lấy Google ID Token từ Google SDK rồi gửi lên Backend xác thực server-side (`GOOGLE_CLIENT_ID`). V1.0 chỉ hỗ trợ Google (`provider: "google"`), **đã bỏ Facebook**.

> [!IMPORTANT] **Cấu hình Google SDK trên Mobile/Web:**  
> Trường `webClientId` (React Native Google Sign-In) hoặc `client_id` (Web) **bắt buộc phải khớp** với biến `GOOGLE_CLIENT_ID` đang cấu hình trên Render Backend để Backend xác minh đúng claim `aud`, nếu lệch sẽ trả về `401 INVALID_PROVIDER_TOKEN`.

- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/sign-in/social`
- **Auth Required:** `No`
- **Rate Limit:** `10 requests / 1 phút` theo IP
- **Request Body:**
  ```json
  {
    "provider": "google",
    "identity_token": "eyJhbGciOiJSUzI1NiIsImtpZCI6...",
    "nonce": "optional-random-nonce",
    "device_id": "optional-device-uuid",
    "platform": "ios"
  }
  ```
- **Response `200 OK` (Đăng nhập thành công):**
  ```json
  {
    "success": true,
    "data": {
      "session": {
        "access_token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
        "refresh_token": "7c82a17a65d14308821b15e03643b520...",
        "token_type": "Bearer",
        "expires_in": 900
      },
      "user": {
        "id": "c1aebc99-9c0b-4ef8-bb6d-6bb9bd380b22",
        "email": "patient.google@gmail.com",
        "account_status": "active",
        "first_setup_completed": false
      }
    },
    "message": "SOCIAL_SIGN_IN_SUCCESS"
  }
  ```
- **Error Responses:**
  - **409 `ACCOUNT_LINK_REQUIRED` (Không tự động gộp tài khoản):** Email Google trùng với một tài khoản mật khẩu có sẵn chưa liên kết. Frontend điều hướng user đăng nhập tài khoản gốc rồi gọi `POST /auth/providers/link`.
    ```json
    {
      "success": false,
      "error": {
        "code": "ACCOUNT_LINK_REQUIRED",
        "message": "This email is already used for a HealMata account. Log in to that account to continue linking."
      }
    }
    ```
  - **400 `AUTH_VALIDATION_ERROR`**: `provider` không phải `"google"` (ví dụ gửi `"facebook"`), trả `"Provider must be google."`.
  - **401 `INVALID_PROVIDER_TOKEN`**: Google ID Token hết hạn, sai chữ ký hoặc sai `GOOGLE_CLIENT_ID` (`aud`).
  - **422 `EMAIL_MISSING`**: Token Google không chứa email đã xác minh.

---

### 5.4. Liên kết Tài khoản Google (`s26`)
Thực hiện sau khi người dùng đã đăng nhập vào tài khoản HealMata và muốn liên kết thêm Google vào tài khoản hiện tại.

- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/providers/link`
- **Auth Required:** **`Yes` (`Authorization: Bearer <access_token>`)**
- **Rate Limit:** `10 requests / 1 phút` theo `userID`
- **Request Body:**
  ```json
  {
    "provider": "google",
    "identity_token": "eyJhbGciOiJSUzI1NiIsImtpZCI6..."
  }
  ```
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "provider": "google",
      "linked_at": "2026-11-03T07:15:00Z"
    },
    "message": "PROVIDER_LINKED_SUCCESS"
  }
  ```
- **Error Responses:**
  - **401 `AUTH_UNAUTHORIZED` / `SESSION_EXPIRED`**: Thiếu hoặc hết hạn Access Token.
  - **409 `PROVIDER_ALREADY_LINKED`**: Tài khoản Google này đã liên kết với người dùng khác.
  - **409 `EMAIL_CONFLICT`**: Email trên Google không trùng email tài khoản đang đăng nhập.
  - **400 `AUTH_VALIDATION_ERROR`**: `provider` khác `"google"`.

---

### 5.5. Kiểm tra & Làm mới Phiên Đăng nhập (`sta01` — Session Check & Token Rotation)

#### Kiểm tra phiên hiện tại (không xoay vòng Refresh Token)
Gọi khi khởi động app (`sta01`) nếu client đang còn `access_token` hợp lệ để kiểm tra nhanh trạng thái tài khoản và gate điều hướng (`next_step`):
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/session`
- **Auth Required:** `Yes` (`Authorization: Bearer <access_token>`)
- **Rate Limit:** `60 requests / 1 phút` theo `userID`
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "authenticated": true,
      "email_verified": true,
      "next_step": "COMPLETE_PROFILE",
      "user": {
        "id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "email": "test@example.com",
        "account_status": "active",
        "first_setup_completed": false
      }
    },
    "message": "SESSION_VALID"
  }
  ```
- **Giá trị `next_step` để Frontend điều hướng:**
  - `"VERIFY_EMAIL"` $\rightarrow$ Màn xác minh email (`s24`).
  - `"COMPLETE_PROFILE"` $\rightarrow$ Màn thiết lập hồ sơ (`s03`).
  - `"READY"` $\rightarrow$ Màn chính (`s04` / `s05`).
- **Error Responses:** `401 AUTH_UNAUTHORIZED` (thiếu/sai token), `401 SESSION_EXPIRED` (access token hết hạn — khi đó gọi `POST /auth/session/restore`), `403 ACCOUNT_DISABLED`.

#### Làm mới Phiên (Token Rotation)
Gọi khi khởi động app hoặc khi `GET /auth/session` / API nghiệp vụ trả `401 SESSION_EXPIRED`:

- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/session/restore`
- **Auth Required:** `No` (Gửi `refresh_token` trong Body)
- **Rate Limit:** `10 requests / 1 phút` theo IP
- **Request Body:**
  ```json
  {
    "refresh_token": "9f83c18b76e27419842c26f04754a631bc25252873fe736b...",
    "device_id": "optional-device-uuid"
  }
  ```
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "session": {
        "access_token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.new_token...",
        "refresh_token": "4a71b29c87f38520953d37e15865b742cd36363984ef847c...",
        "token_type": "Bearer",
        "expires_in": 900
      },
      "user": {
        "id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "email": "test@example.com",
        "account_status": "active",
        "first_setup_completed": true
      }
    },
    "message": "SESSION_RESTORED"
  }
  ```
- **Error Responses & Bảo mật (Token Reuse Detection):**
  - **401 `SESSION_EXPIRED`**: `refresh_token` không tồn tại hoặc đã hết hạn (mặc định 7 ngày).
  - **401 `SESSION_REVOKED`**: `refresh_token` đã bị xoay vòng/thu hồi trước đó mà vẫn gửi lại $\rightarrow$ Backend lập tức thu hồi toàn bộ phiên của user $\rightarrow$ Frontend **bắt buộc** xóa Secure Storage và điều hướng về `s02`.
  - **403 `ACCOUNT_DISABLED`**: Tài khoản bị khóa.

---

### 5.6. Khôi phục Mật khẩu (`s25` — 2 bước OTP)
**Chính sách OTP:** Mã `6 chữ số`, hiệu lực `10 phút`, nhập sai tối đa `5 lần` (lần 6 trở đi bị khóa mã, phải xin mã mới), cooldown gửi lại `60 giây`.

#### Bước 1: Yêu cầu gửi mã OTP khôi phục
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/recovery`
- **Auth Required:** `No`
- **Rate Limit:** `3 requests / 5 phút` theo IP *(kèm cooldown OTP 60s ở tầng service)*
- **Request Body:**
  ```json
  {
    "email": "patient@example.com"
  }
  ```
- **Response `200 OK` (Anti-User Enumeration):**
  Luôn trả về cấu trúc giống nhau dù email có tồn tại hay không:
  ```json
  {
    "success": true,
    "data": {
      "delivery_channel": "email",
      "resend_available_in_seconds": 60
    },
    "message": "RECOVERY_INSTRUCTIONS_SENT"
  }
  ```

#### Bước 2: Xác nhận mã OTP & Đặt mật khẩu mới
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/recoveries/confirm`
- **Auth Required:** `No`
- **Rate Limit:** `10 requests / 1 phút` theo IP
- **Quy tắc mật khẩu mới (`AUTH-02`):** Độ dài **8–72 bytes**, bắt buộc có ít nhất 1 chữ hoa (`A-Z`), 1 chữ thường (`a-z`), 1 chữ số (`0-9`), và 1 ký tự đặc biệt.
- **Request Body:**
  ```json
  {
    "email": "patient@example.com",
    "code": "123456",
    "new_password": "NewStrongPassword1!"
  }
  ```
- **Response `200 OK`:**
  Đổi mật khẩu thành công và **thu hồi toàn bộ phiên đang đăng nhập** trên mọi thiết bị:
  ```json
  {
    "success": true,
    "data": {
      "email": "patient@example.com",
      "sessions_revoked": true
    },
    "message": "PASSWORD_RESET_SUCCESS"
  }
  ```
- **Error Responses:**
  - **400 `WEAK_PASSWORD`**: Mật khẩu mới không đạt chuẩn 8–72 bytes + hoa/thường/số/ký tự đặc biệt.
    ```json
    {
      "success": false,
      "error": {
        "code": "WEAK_PASSWORD",
        "message": "Password must be 8-72 characters and include uppercase, lowercase, number, and special character."
      }
    }
    ```
  - **400 `OTP_INVALID_OR_EXPIRED`**: Sai mã OTP, quá 10 phút, đã dùng hoặc vượt quá 5 lần thử sai.
    ```json
    {
      "success": false,
      "error": {
        "code": "OTP_INVALID_OR_EXPIRED",
        "message": "Verification code is invalid, expired, or has exceeded maximum attempts."
      }
    }
    ```
  - **400 `AUTH_VALIDATION_ERROR`**: Email sai định dạng hoặc thiếu trường bắt buộc.
  - **403 `ACCOUNT_DISABLED`**: Tài khoản đang bị khóa/vô hiệu hóa.

---

### 5.7. Đăng ký Tài khoản Email & Xác minh OTP (`s23`, `s24` — 3 bước)

#### Bước 1: Đăng ký tài khoản mới (`s23`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/registrations`
- **Auth Required:** `No`
- **Rate Limit:** `5 requests / 1 phút` theo IP
- **Ràng buộc input:**
  - `email`: Bắt buộc, định dạng email chuẩn (từ chối dạng `"Alice <a@b.com>"`), backend tự `trim` + `lowercase`.
  - `password`: Bắt buộc, chuẩn `AUTH-02` (8–72 bytes, có chữ hoa, chữ thường, số, ký tự đặc biệt).
  - `full_name`: Tùy chọn, tối đa `255` ký tự (`utf8` runes).
- **Request Body:**
  ```json
  {
    "email": "patient.new@example.com",
    "password": "StrongPassword1!",
    "full_name": "Nguyen Van A"
  }
  ```
- **Response `201 Created`:**
  Tạo user với `email_verified_at = NULL`, gửi OTP 6 số qua email và yêu cầu xác minh tại màn `s24`:
  ```json
  {
    "success": true,
    "data": {
      "email": "patient.new@example.com",
      "verification_required": true
    },
    "message": "REGISTRATION_VERIFICATION_REQUIRED"
  }
  ```
- **Error Responses:**
  - **400 `WEAK_PASSWORD`**: Mật khẩu yếu.
  - **400 `AUTH_VALIDATION_ERROR`**: Email sai định dạng hoặc `full_name > 255` ký tự.
  - **409 `REGISTRATION_CONFLICT`**: Email đã tồn tại trong hệ thống.
    ```json
    {
      "success": false,
      "error": {
        "code": "REGISTRATION_CONFLICT",
        "message": "Unable to create account with this email. Please sign in or use account recovery."
      }
    }
    ```

#### Bước 2: Gửi / Gửi lại mã OTP xác minh Email (`s24`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/email-verifications`
- **Auth Required:** `No`
- **Rate Limit:** `5 requests / 5 phút` theo IP *(cooldown OTP 60s)*
- **Request Body:**
  ```json
  {
    "email": "patient.new@example.com"
  }
  ```
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "delivery_channel": "email",
      "resend_available_in_seconds": 60
    },
    "message": "EMAIL_VERIFICATION_SENT"
  }
  ```

#### Bước 3: Xác nhận mã OTP Email (`s24`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/email-verifications/confirm`
- **Auth Required:** `No`
- **Rate Limit:** `10 requests / 1 phút` theo IP
- **Request Body:**
  ```json
  {
    "email": "patient.new@example.com",
    "code": "123456"
  }
  ```
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "email": "patient.new@example.com",
      "verified": true
    },
    "message": "EMAIL_VERIFIED"
  }
  ```
  *(Sau bước này, Frontend điều hướng về `s02` để người dùng đăng nhập và nhận `session` tokens).*
- **Error Responses:** `400 OTP_INVALID_OR_EXPIRED`, `400 AUTH_VALIDATION_ERROR`, `403 ACCOUNT_DISABLED`, `429 RATE_LIMITED`.

---

### 5.8. Hồ sơ Bệnh nhân & Onboarding (`s03`, `s05`)

#### Lấy danh sách hồ sơ của tài khoản đang đăng nhập
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles`
- **Auth Required:** `Yes` (`Authorization: Bearer <access_token>`)
- **Rate Limit:** `60 requests / 1 phút` theo `userID`
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "items": [
        {
          "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
          "owner_account_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
          "display_name": "Test Patient Mai",
          "timezone": "Asia/Ho_Chi_Minh",
          "created_at": "2026-11-09T07:00:00Z",
          "updated_at": "2026-11-09T07:00:00Z"
        }
      ]
    },
    "message": "PROFILES_FOUND"
  }
  ```
  *(Nếu user mới chưa tạo hồ sơ nào, `items` luôn là mảng rỗng `[]`, không bao giờ là `null`).*

#### Tạo hồ sơ mới (hoàn tất Onboarding `s03`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles`
- **Auth Required:** `Yes` (`Authorization: Bearer <access_token>`)
- **Rate Limit:** `20 requests / 1 phút` theo `userID`
- **Request Body:**
  ```json
  {
    "display_name": "Patient Mai",
    "timezone": "Asia/Ho_Chi_Minh"
  }
  ```
  - `display_name`: Bắt buộc, khác rỗng sau khi trim, tối đa `255` ký tự.
  - `timezone`: Tùy chọn; phải là tên IANA timezone hợp lệ (nếu bỏ trống mặc định `"Asia/Ho_Chi_Minh"`).
  - **Side effect:** Trong cùng 1 transaction, backend tạo bản ghi trong `profiles` và cập nhật `users.first_setup_completed = true`.
- **Response `201 Created`:**
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "d2f1a8c4-3b9e-4c11-9a22-8f12c3456789",
      "owner_account_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "display_name": "Patient Mai",
      "timezone": "Asia/Ho_Chi_Minh",
      "created_at": "2026-12-14T03:00:00Z",
      "updated_at": "2026-12-14T03:00:00Z"
    },
    "message": "PROFILE_CREATED"
  }
  ```
- **Error Responses (Profile Module):**
  - **401 `AUTH_UNAUTHORIZED` / `SESSION_EXPIRED`** (từ middleware `RequireAuth`) hoặc `AUTH_REQUIRED` (nếu thiếu user context).
  - **422 `VALIDATION_FAILED`**: `display_name` rỗng / > 255 ký tự, JSON sai hoặc `timezone` không thuộc chuẩn IANA.
    ```json
    {
      "success": false,
      "error": {
        "code": "VALIDATION_FAILED",
        "message": "timezone must be a valid IANA timezone name."
      }
    }
    ```

---

### 5.9. Đăng xuất & Thu hồi Phiên (`s19` — Logout / Revoke Session)
- **Method:** `DELETE`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/session`
- **Auth Required:** `Yes` (`Authorization: Bearer <access_token>`)
- **Rate Limit:** `10 requests / 1 phút` theo `userID`
- **Request Body:**
  ```json
  {
    "refresh_token": "9f83c18b76e27419842c26f04754a631bc25252873fe736b",
    "all_devices": false
  }
  ```
  *(Truyền `all_devices: true` để thu hồi toàn bộ phiên đăng nhập trên mọi thiết bị).*
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "logged_out_at": "2026-11-16T10:20:00Z"
    },
    "message": "LOGOUT_SUCCESS"
  }
  ```
- **Xử lý phía Frontend/Mobile (Bắt buộc):**
  1. Gửi `DELETE /api/v1/auth/session`.
  2. Dù thành công hay offline, client bắt buộc xóa `access_token` và `refresh_token` khỏi Keychain / EncryptedSharedPreferences, xóa cache dữ liệu cục bộ, reset Global State và điều hướng về `s02`.

---

## 6. Bảng Tổng hợp Mã Lỗi Chuẩn Hóa (Flow 01: Auth & Profiles)

| Error Code | HTTP Status | Nguồn | Ý nghĩa & Hướng dẫn xử lý cho Frontend |
| :--- | :---: | :--- | :--- |
| `AUTH_BAD_REQUEST` | 400 | Auth | Cú pháp JSON không hợp lệ. |
| `AUTH_VALIDATION_ERROR` | 400 | Auth | Thiếu trường bắt buộc, email sai định dạng, `full_name > 255`, hoặc `provider != "google"`. |
| `WEAK_PASSWORD` | 400 | Auth | Mật khẩu không đạt chuẩn `AUTH-02` (8–72 bytes, chữ hoa, chữ thường, số, ký tự đặc biệt). |
| `OTP_INVALID_OR_EXPIRED` | 400 | Auth | Mã OTP sai, hết hạn (`10 phút`), đã dùng hoặc nhập sai quá `5 lần`. |
| `AUTH_UNAUTHORIZED` | 401 | Auth / MW | Thiếu hoặc sai format `Authorization: Bearer <token>`. |
| `AUTH_REQUIRED` | 401 | Profile | Thiếu ngữ cảnh user đã xác thực khi truy cập `/profiles`. |
| `INVALID_CREDENTIALS` | 401 | Auth | Sai email hoặc mật khẩu (chống dò quét thông tin). |
| `INVALID_PROVIDER_TOKEN` | 401 | Auth | Google ID Token hết hạn, giả mạo hoặc sai `GOOGLE_CLIENT_ID`. |
| `SESSION_EXPIRED` | 401 | Auth / MW | Access Token hoặc Refresh Token đã hết hạn. Gọi `/session/restore` hoặc đăng nhập lại. |
| `SESSION_REVOKED` | 401 | Auth | Refresh Token cũ bị tái sử dụng / thu hồi toàn phiên. Xóa token và đẩy về `s02`. |
| `ACCOUNT_DISABLED` | 403 | Auth / MW | Tài khoản bị khóa (`disabled` hoặc `deleted`). |
| `EMAIL_VERIFICATION_REQUIRED` | 403 | Auth | Tài khoản Email chưa xác minh OTP (`email_verified_at == NULL`). Chuyển sang `s24`. |
| `REGISTRATION_CONFLICT` | 409 | Auth | Email đã tồn tại khi đăng ký (`s23`). Gợi ý đăng nhập hoặc khôi phục mật khẩu. |
| `ACCOUNT_LINK_REQUIRED` | 409 | Auth | Email Google trùng tài khoản mật khẩu có sẵn. Đăng nhập mật khẩu rồi gọi `/providers/link`. |
| `PROVIDER_ALREADY_LINKED` | 409 | Auth | Tài khoản Google đã gắn với user HealMata khác. |
| `EMAIL_CONFLICT` | 409 | Auth | Email từ Google không khớp với email tài khoản đang đăng nhập khi link. |
| `EMAIL_MISSING` | 422 | Auth | Tài khoản Google không cung cấp email đã xác minh. |
| `VALIDATION_FAILED` | 422 | Profile | Thiếu/vượt quá độ dài `display_name` hoặc `timezone` không hợp lệ IANA. |
| `RATE_LIMITED` | 429 | Auth / MW | Vượt ngưỡng giới hạn request. Đọc header `Retry-After` để hiển thị đếm ngược. |
| `AUTH_INTERNAL_ERROR` / `INTERNAL_ERROR` | 500 | Auth / Profile | Lỗi máy chủ nội bộ. Hiển thị thông báo thử lại sau. |

---

## 7. Bảng Rate Limit & Checklist Kiểm thử Tích hợp FE (Flow 01)

### 7.1. Ngưỡng Rate Limit đang áp dụng
| Endpoint | Ngưỡng tối đa | Khóa giới hạn (Key) |
| :--- | :---: | :---: |
| `POST /auth/registrations` | `5 req / 1 phút` | Client IP |
| `POST /auth/email-verifications` | `5 req / 5 phút` | Client IP *(kèm OTP cooldown 60s)* |
| `POST /auth/email-verifications/confirm` | `10 req / 1 phút` | Client IP |
| `POST /auth/sign-in/email` | `5 req / 1 phút` | Client IP |
| `POST /auth/sign-in/social` | `10 req / 1 phút` | Client IP |
| `POST /auth/recovery` | `3 req / 5 phút` | Client IP *(kèm OTP cooldown 60s)* |
| `POST /auth/recoveries/confirm` | `10 req / 1 phút` | Client IP |
| `GET /auth/session` | `60 req / 1 phút` | `userID` |
| `POST /auth/session/restore` | `10 req / 1 phút` | Client IP |
| `POST /auth/providers/link` | `10 req / 1 phút` | `userID` |
| `DELETE /auth/session` | `10 req / 1 phút` | `userID` |
| `GET /profiles` | `60 req / 1 phút` | `userID` |
| `POST /profiles` | `20 req / 1 phút` | `userID` |

### 7.2. Kịch bản E2E FE cần test trước khi bàn giao Flow 01
1. **Đăng ký mới (`s23` $\rightarrow$ `s24` $\rightarrow$ `s02` $\rightarrow$ `s03`)**:
   - Đăng ký mật khẩu yếu $\rightarrow$ chặn `400 WEAK_PASSWORD`.
   - Đăng ký hợp lệ $\rightarrow$ nhận `201 REGISTRATION_VERIFICATION_REQUIRED`.
   - Thử đăng nhập ngay trước khi nhập OTP $\rightarrow$ nhận `403 EMAIL_VERIFICATION_REQUIRED` $\rightarrow$ điều hướng `s24`.
   - Nhập OTP 6 số từ email vào `/email-verifications/confirm` $\rightarrow$ `200 EMAIL_VERIFIED`.
   - Đăng nhập lại (`s02`) $\rightarrow$ `200 SIGN_IN_SUCCESS` với `first_setup_completed: false` $\rightarrow$ chuyển sang `s03`.
   - Tạo hồ sơ `POST /profiles` $\rightarrow$ `201 PROFILE_CREATED` (`first_setup_completed` tự chuyển thành `true`).
2. **Quên mật khẩu (`s25`)**:
   - Gọi `POST /auth/recovery` $\rightarrow$ nhận `200 RECOVERY_INSTRUCTIONS_SENT`.
   - Gọi `POST /auth/recoveries/confirm` với OTP + `new_password` $\rightarrow$ `200 PASSWORD_RESET_SUCCESS` (`sessions_revoked: true`).
   - Thử dùng `refresh_token` cũ gọi `/session/restore` $\rightarrow$ nhận `401 SESSION_REVOKED` (xác nhận toàn bộ phiên cũ đã bị hủy).
3. **Google Sign-In & Account Linking (`s02` $\rightarrow$ `s26`)**:
   - Đăng nhập Google với email đã có tài khoản mật khẩu chưa link $\rightarrow$ nhận `409 ACCOUNT_LINK_REQUIRED`.
   - Đăng nhập mật khẩu lấy `access_token` $\rightarrow$ gọi `POST /auth/providers/link` $\rightarrow$ `200 PROVIDER_LINKED_SUCCESS`.
   - Đăng xuất (`DELETE /auth/session`) rồi đăng nhập lại bằng Google $\rightarrow$ `200 SOCIAL_SIGN_IN_SUCCESS`.

### 7.3. Quy tắc Axios / Fetch Interceptor bắt buộc phía Frontend
1. **Single-Flight Refresh Queue (Tránh kích hoạt nhầm `401 SESSION_REVOKED`):**
   - Backend áp dụng **Refresh Token Rotation** + **Token Reuse Detection**. Nếu màn hình gọi 2–3 API song song và cùng nhận `401 SESSION_EXPIRED`, Interceptor **chỉ được gọi `POST /auth/session/restore` đúng 1 lần** (dùng mutex / shared Promise) rồi gắn token mới cho các request đang chờ.
   - Nếu gọi `/auth/session/restore` 2 lần đồng thời với cùng 1 `refresh_token` cũ, request thứ 2 sẽ bị coi là lộ token và trả `401 SESSION_REVOKED` (thu hồi toàn bộ phiên).
2. **Xử lý `429 RATE_LIMITED`:**
   - Khi nhận HTTP `429`, đọc header `Retry-After` (tính bằng giây) để hiển thị đồng hồ đếm ngược khóa nút gửi OTP / đăng nhập tương ứng.
3. **Khởi động app (`sta01`):**
   - Nếu có `access_token` trong Secure Storage $\rightarrow$ gọi `GET /api/v1/auth/session` để điều hướng theo `next_step` (`VERIFY_EMAIL` $\rightarrow$ `s24`, `COMPLETE_PROFILE` $\rightarrow$ `s03`, `READY` $\rightarrow$ `s04`/`s05`).
   - Nếu `GET /auth/session` trả `401 SESSION_EXPIRED` $\rightarrow$ gọi `POST /api/v1/auth/session/restore` bằng `refresh_token`. Nếu restore cũng trả `401` (`SESSION_EXPIRED` / `SESSION_REVOKED`) $\rightarrow$ xóa Secure Storage và đưa về `s02`.

---

# PHẦN 2: FLOW 02 — QUẢN LÝ LỊCH UỐNG THUỐC (MEDICATION MODULE)
*(Đối chiếu Prototype Flow 02: Màn s10, s11, s11-review, s28, s11-edit và popup HM-POP-04)*

## 1. Khái niệm Cốt lõi & Quy tắc Tích hợp cho Frontend

### 1.1. Header bắt buộc cho tất cả API Medication
- **Authorization:** `Bearer <access_token>` (Bắt buộc). Backend tự động trích xuất Account ID từ token và kiểm tra quyền sở hữu đối với `profileId`. Không bao giờ tin cậy ID gửi từ client.
- **Idempotency-Key:** Header `Idempotency-Key: <UUID>` **bắt buộc** đối với tất cả các thao tác ghi (`POST` tạo lịch, `PATCH` sửa lịch, `POST` dừng lịch).
  - Client tự sinh một chuỗi UUID v4 trước khi gửi request.
  - Khi gặp lỗi mạng / timeout / chưa rõ kết quả: Client gửi lại **chính xác** request với cùng `Idempotency-Key`.
  - Backend cam kết thực thi đúng 1 lần duy nhất và trả về kết quả đã lưu mà không tạo bản ghi mới hay tăng version nhiều lần.

### 1.2. Optimistic Concurrency Control (OCC)
- Khi chỉnh sửa (`PATCH`) hoặc dừng lịch (`POST .../stop`), client **bắt buộc** gửi kèm `expected_version` (phiên bản hiện tại client đang giữ).
- Nếu phiên bản trên server đã bị thay đổi bởi thiết bị/phiên khác $\rightarrow$ Server trả về `409 Conflict` với mã lỗi `VERSION_CONFLICT`.
- **Xử lý trên Frontend:** Khi nhận `409 VERSION_CONFLICT`, Frontend gọi lại `GET` để tải phiên bản mới nhất, thông báo người dùng và hiển thị dữ liệu mới.

### 1.3. Định dạng Quy tắc lặp lại (Recurrence Rule)
Áp dụng trong `CreateScheduleRequest` và `UpdateScheduleRequest`:
- `type`: `"DAILY"` (Hằng ngày), `"WEEKDAYS"` (Các ngày trong tuần), `"ONE_TIME"` (Một lần duy nhất).
- `local_times`: Mảng các mốc giờ uống dạng `["HH:mm"]` theo định dạng 24h (ví dụ `["08:00", "20:00"]`).
- `start_date`: Định dạng ngày bắt đầu `YYYY-MM-DD` (bắt buộc).
- `end_date`: Định dạng ngày kết thúc `YYYY-MM-DD` (tùy chọn).
- `days_of_week`: Mảng số nguyên `[1, 2, ..., 7]` (1=Thứ 2, ..., 7=Chủ nhật) khi `type` là `"WEEKDAYS"`.

---

## 2. Dữ liệu Hồ Sơ & Lịch Thuốc Mẫu có sẵn trên Render Database

Hệ thống cơ sở dữ liệu trên Render đã được seed sẵn các hồ sơ và lịch thuốc mẫu để Frontend kiểm thử ngay các luồng nghiệp vụ mà không cần tự tạo dữ liệu phức tạp:

| Dữ liệu | Giá trị ID (UUID) | Thuộc tài khoản | Mục đích sử dụng cho Frontend |
| :--- | :--- | :---: | :--- |
| **Profile ID chính (Profile A)** | `a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11` | `test@example.com` | Hồ sơ chính (*Test Patient Mai*). Sử dụng làm `{profileId}` cho các API: Tạo lịch mới, Lấy danh sách, Sửa lịch, Dừng lịch. |
| **Profile ID phụ (Profile B)** | `a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a99` | `test@example.com` | Hồ sơ thứ 2 của cùng người dùng (*Profile B*). Dùng để test tính năng chuyển đổi hồ sơ trên app và kiểm tra lọc danh sách không bị lẫn lộn. |
| **Profile ID của người khác** | `b0eebc99-9c0b-4ef8-bb6d-6bb9bd380a22` | `other_user@example.com` | Hồ sơ thuộc người dùng khác. Sử dụng để test bảo mật: nếu dùng token của `test@example.com` mà gọi vào ID này sẽ nhận đúng mã lỗi `403 ACCESS_DENIED`. |
| **Schedule ID đã dừng sẵn** | `11e5b674-fa54-47ec-bec4-b07c662021c6` | `test@example.com` | Lịch thuốc mẫu đã ở trạng thái `STOPPED` (*Viên uống bổ não ngày làm việc*). Dùng để FE test giao diện màn hình s28 hiển thị lịch đã dừng và disable nút dừng. |

---

## 3. Chi tiết các API Endpoints (Flow 02)

### 2.1. Tạo Lịch Uống Thuốc Mới
Tạo lịch uống thuốc mới cho một hồ sơ bệnh nhân, tự động sinh các liều uống dự kiến (Dose Occurrences) trong 30 ngày tới.
- **Màn hình trong Prototype:** `s11-review`
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/medication-schedules`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "medication_name": "Amlodipine 5mg",
    "instructions": "Uống 1 viên sau bữa ăn sáng",
    "recurrence": {
      "type": "DAILY",
      "local_times": ["08:00"],
      "start_date": "2026-11-10",
      "end_date": "2026-12-10"
    },
    "timezone": "Asia/Ho_Chi_Minh"
  }
  ```
  *(Trường `timezone` tùy chọn; nếu bỏ trống, backend sẽ tự động lấy múi giờ của profile hoặc mặc định `Asia/Ho_Chi_Minh`)*.
- **Response `201 Created`:**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "c1f72740-9ec8-417c-a496-e2609fa2a884",
      "operation_status": "SUCCEEDED",
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "schedule_id": "18f99e3d-71b3-4638-b7eb-d119fcdae580",
      "version": 1,
      "status": "ACTIVE",
      "effective_at": "2026-11-09T08:00:00Z",
      "occurrences_count": 31
    },
    "message": "MEDICATION_SCHEDULE_CREATED"
  }
  ```

---

### 2.2. Danh Sách Lịch Thuốc của Hồ Sơ (Phân Trang & Lọc)
Lấy danh sách các lịch thuốc đang quản lý trong hồ sơ, hỗ trợ phân trang và lọc theo trạng thái hiệu lực.
- **Màn hình trong Prototype:** `s10` (Thuốc của tôi)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/medication-schedules`
- **Query Parameters:**
  - `page`: Số thứ tự trang (mặc định: `1`, số nguyên $> 0$).
  - `limit`: Số phần tử trên mỗi trang (mặc định: `20`, tối đa `100`).
  - `status`: Lọc theo trạng thái: `"ACTIVE"` (Đang hiệu lực) hoặc `"STOPPED"` (Đã dừng). Bỏ trống để lấy tất cả.
- **Ví dụ gọi:** `GET /profiles/{profileId}/medication-schedules?page=1&limit=20&status=ACTIVE`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "items": [
        {
          "schedule_id": "18f99e3d-71b3-4638-b7eb-d119fcdae580",
          "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
          "status": "ACTIVE",
          "version": 1,
          "medication_name": "Amlodipine 5mg",
          "instructions": "Uống 1 viên sau bữa ăn sáng",
          "recurrence": {
            "type": "DAILY",
            "local_times": ["08:00"],
            "start_date": "2026-11-10",
            "end_date": "2026-12-10"
          },
          "effective_period": {
            "start_date": "2026-11-10",
            "end_date": "2026-12-10"
          },
          "timezone": "Asia/Ho_Chi_Minh",
          "effective_at": "2026-11-09T08:00:00Z",
          "reminder_status": {
            "enabled": true,
            "updated_at": "2026-11-09T08:00:00Z"
          },
          "created_at": "2026-11-09T08:00:00Z",
          "updated_at": "2026-11-09T08:00:00Z"
        }
      ],
      "pagination": {
        "page": 1,
        "limit": 20,
        "total_items": 1,
        "total_pages": 1,
        "has_more": false
      }
    },
    "message": "MEDICATION_SCHEDULES_FOUND"
  }
  ```
  *(Khi profile chưa có lịch nào, backend luôn trả về `items: []` rỗng, tuyệt đối không trả `null`)*.

---

### 2.3. Chi Tiết Lịch Uống Thuốc
Lấy thông tin snapshot phiên bản hiện tại của một lịch thuốc.
- **Màn hình trong Prototype:** `s28` (Chi tiết lịch thuốc)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/medication-schedules/{scheduleId}`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "schedule_id": "18f99e3d-71b3-4638-b7eb-d119fcdae580",
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "status": "ACTIVE",
      "version": 1,
      "medication_name": "Amlodipine 5mg",
      "instructions": "Uống 1 viên sau bữa ăn sáng",
      "recurrence": {
        "type": "DAILY",
        "local_times": ["08:00"],
        "start_date": "2026-11-10",
        "end_date": "2026-12-10"
      },
      "effective_period": {
        "start_date": "2026-11-10",
        "end_date": "2026-12-10"
      },
      "timezone": "Asia/Ho_Chi_Minh",
      "effective_at": "2026-11-09T08:00:00Z",
      "created_at": "2026-11-09T08:00:00Z",
      "updated_at": "2026-11-09T08:00:00Z"
    },
    "message": "MEDICATION_SCHEDULE_FOUND"
  }
  ```

---

### 2.4. Chỉnh Sửa Lịch Uống Thuốc (OCC & Idempotency)
Cập nhật thông tin lịch thuốc (tên thuốc, giờ uống, chu kỳ lặp...). Hệ thống sẽ tăng `version`, lưu revision mới, dọn dẹp các liều tương lai chưa ghi nhận và tính toán lại liều mới.
- **Màn hình trong Prototype:** `s11-edit` $\rightarrow$ `s11-review`
- **Method:** `PATCH`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/medication-schedules/{scheduleId}`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 1,
    "medication_name": "Amlodipine 10mg",
    "instructions": "Bác sĩ tăng liều: Uống 1 viên sau ăn sáng",
    "recurrence": {
      "type": "DAILY",
      "local_times": ["08:30"],
      "start_date": "2026-11-10"
    }
  }
  ```
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "d9812a10-410a-4a25-92ca-49d71c4c1a89",
      "operation_status": "SUCCEEDED",
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "schedule_id": "18f99e3d-71b3-4638-b7eb-d119fcdae580",
      "version": 2,
      "status": "ACTIVE",
      "effective_at": "2026-11-09T09:00:00Z",
      "occurrences_count": 30
    },
    "message": "MEDICATION_SCHEDULE_UPDATED"
  }
  ```

---

### 2.5. Dừng Lịch Uống Thuốc trong App
Dừng một lịch thuốc đang hiệu lực. Hệ thống sẽ chuyển trạng thái sang `"STOPPED"`, hủy bỏ các liều dùng tương lai chưa uống (`PENDING`), đồng thời **bảo tồn 100% dữ liệu lịch sử ghi nhận (`TAKEN`, `SKIPPED`) trước đó**.
- **Màn hình trong Prototype:** `s28` (Nút *"Dừng lịch trong app"* $\rightarrow$ Popup `HM-POP-04`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/medication-schedules/{scheduleId}/stop`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 2
  }
  ```
  *(Có thể truyền thêm `"stopped_at": "2026-11-09T18:00:00Z"` nếu người dùng chọn dừng từ một thời điểm cụ thể)*.
- **Response `200 OK`:**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "e2a1b940-19ef-4c8d-8a2b-871c50e23812",
      "operation_status": "SUCCEEDED",
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "schedule_id": "18f99e3d-71b3-4638-b7eb-d119fcdae580",
      "version": 3,
      "status": "STOPPED",
      "effective_at": "2026-11-09T09:30:00Z",
      "reminder_status": {
        "enabled": false,
        "updated_at": "2026-11-09T09:30:00Z"
      }
    },
    "message": "MEDICATION_SCHEDULE_STOPPED"
  }
  ```
- **Hành vi xử lý trên Mobile:**
  - Khi nhận `reminder_status.enabled == false`, App gọi Native Notification Manager để hủy toàn bộ các local notifications đã lên lịch cho `schedule_id` này.
  - Cập nhật UI màn hình `s28` hiển thị pill trạng thái `"Đã dừng"` và disable nút dừng.

---

# PHẦN 3: FLOW 03 & TRA CỨU OPERATION — HÔM NAY, GHI NHẬN & HIỆU CHỈNH THUỐC
*(Đối chiếu Prototype Flow 03: `s04`, `s12`, `s13`, `s13-edit`, `s38`)*

## 1. Chi tiết các API Endpoints (Flow 03 & Flow 09 Operation Lookup)

### 3.1. Lịch Hôm nay của Hồ sơ (`s04`)
Lấy toàn bộ các lần dùng thuốc (`DoseOccurrence`) trong một ngày theo **múi giờ của hồ sơ**, kèm tổng hợp số lượng và các thao tác hợp lệ (`allowed_actions`).
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/today?date=YYYY-MM-DD` *(bỏ trống `date` mặc định lấy hôm nay theo múi giờ hồ sơ)*
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`TODAY_SCHEDULE_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "date": "2026-12-15",
      "timezone": "Asia/Ho_Chi_Minh",
      "summary": {
        "total": 2,
        "confirmed": 1,
        "unconfirmed": 1,
        "skipped": 0
      },
      "items": [
        {
          "occurrence_id": "occ_7e8f9a10b2c3d4e5f6071829",
          "schedule_id": "18f99e3d-71b3-4638-b7eb-d119fcdae580",
          "schedule_version": 1,
          "medication_name": "Amlodipine 5mg",
          "instructions": "Uống 1 viên sau bữa ăn sáng",
          "scheduled_at": "2026-12-15T01:00:00Z",
          "timezone": "Asia/Ho_Chi_Minh",
          "status": "PENDING",
          "report_status": "UNCONFIRMED",
          "version": 1,
          "allowed_actions": ["CONFIRM_TAKEN", "SKIP"]
        }
      ]
    },
    "message": "TODAY_SCHEDULE_FOUND"
  }
  ```

---

### 3.2. Chi tiết Lần dùng Thuốc (`s12`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/dose-occurrences/{occurrenceId}`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`DOSE_OCCURRENCE_FOUND`):**
```json
{
  "success": true,
  "message": "DOSE_OCCURRENCE_FOUND",
  "data": {
    "occurrence_id": "occ_01J...",
    "profile_id": "prof_01J...",
    "schedule_id": "sched_01J...",
    "schedule_version": 1,
    "medication_name": "Metformin 500mg",
    "instructions": "Uống sau bữa sáng",
    "scheduled_at": "2026-12-15T08:00:00+07:00",
    "timezone": "Asia/Ho_Chi_Minh",
    "status": "ACTIVE",
    "report_status": "CONFIRMED",
    "version": 2,
    "current_event": {
      "event_id": "evt_01J...",
      "occurrence_id": "occ_01J...",
      "operation_id": "op_01J...",
      "actor_account_id": "acc_01J...",
      "type": "CONFIRM_TAKEN",
      "reported_taken_at": "2026-12-15T08:12:00+07:00",
      "recorded_at": "2026-12-15T08:12:05Z",
      "note": "Đã uống sau ăn"
    },
    "events": [
      {
        "event_id": "evt_01J...",
        "occurrence_id": "occ_01J...",
        "operation_id": "op_01J...",
        "actor_account_id": "acc_01J...",
        "type": "CONFIRM_TAKEN",
        "reported_taken_at": "2026-12-15T08:12:00+07:00",
        "recorded_at": "2026-12-15T08:12:05Z",
        "note": "Đã uống sau ăn"
      }
    ],
    "allowed_actions": ["AMEND"]
  }
}
```
> **Lưu ý:** `events[]` sắp xếp mới nhất trước. Khi `report_status = "UNCONFIRMED"`, `allowed_actions` là `["CONFIRM_TAKEN", "SKIP"]`; khi đã ghi nhận (`CONFIRMED` hoặc `SKIPPED`), `allowed_actions` là `["AMEND"]`.

---

### 3.3. Ghi nhận / Bỏ qua / Hiệu chỉnh / Bỏ xác nhận (`s12`, `s13-edit`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/dose-occurrences/{occurrenceId}/events`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>` *(nên luôn gửi để chống ghi trùng khi mất mạng/retry)*
  - `Content-Type: application/json`
- **Các loại `type` hợp lệ:**
  - `"CONFIRM_TAKEN"`: Xác nhận đã uống khi `status == "PENDING"` (`reported_taken_at` tùy chọn chuẩn RFC3339, bỏ trống mặc định `NOW()`).
  - `"SKIP"`: Đánh dấu bỏ qua khi `status == "PENDING"`.
  - `"AMEND"`: Hiệu chỉnh giờ uống khi `status == "TAKEN"` — **bắt buộc** truyền `target_event_id` (UUID của `current_event.event_id`) và `reported_taken_at`.
  - `"UNCONFIRM"`: Bỏ xác nhận nhầm khi `status` là `TAKEN` hoặc `SKIPPED` — **bắt buộc** truyền `target_event_id` (đưa lần dùng về `UNCONFIRMED` và vẫn giữ dấu vết event).
- **Chính sách cửa sổ thời gian:** Chỉ cho ghi nhận sớm tối đa **`2 giờ`** trước `scheduled_at`, ghi bù/hiệu chỉnh trong vòng **`7 ngày`**, và `reported_taken_at <= NOW() + 5 phút`.
- **Request Body ví dụ (`CONFIRM_TAKEN`):**
  ```json
  {
    "type": "CONFIRM_TAKEN",
    "expected_version": 1,
    "reported_taken_at": "2026-12-15T08:02:00+07:00",
    "note": "Đã uống sau ăn sáng"
  }
  ```
- **Response `201 Created` (`DOSE_EVENT_RECORDED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "29f9d15d-c6c1-4564-b0e0-0b29cebd4a90",
      "operation_status": "SUCCEEDED",
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "occurrence_id": "occ_7e8f9a10b2c3d4e5f6071829",
      "event_id": "e1a2b3c4-d5e6-4f78-9012-abcdef123456",
      "actor_account_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "occurrence_version": 2,
      "scheduled_at": "2026-12-15T01:00:00Z",
      "reported_taken_at": "2026-12-15T01:02:00Z",
      "recorded_at": "2026-12-15T01:03:11Z",
      "report_status": "CONFIRMED"
    },
    "message": "DOSE_EVENT_RECORDED"
  }
  ```

---

### 3.4. Lịch sử Ghi nhận Thuốc (`s13` — Cursor Pagination)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/dose-history?from=YYYY-MM-DD&to=YYYY-MM-DD&cursor=<opaque>&limit=20`
- **Headers:** `Authorization: Bearer <access_token>`
- **Ràng buộc:** Mặc định 30 ngày gần nhất, khoảng `from`–`to` tối đa `90 ngày`, `limit` mặc định `20` (tối đa `100`).
- **Response `200 OK` (`DOSE_HISTORY_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "prof_01J...",
      "from": "2026-12-08",
      "to": "2026-12-15",
      "timezone": "Asia/Ho_Chi_Minh",
      "items": [
        {
          "event_id": "evt_02J...",
          "occurrence_id": "occ_01J...",
          "schedule_id": "sched_01J...",
          "schedule_version": 1,
          "medication_name": "Metformin 500mg",
          "scheduled_at": "2026-12-15T08:00:00+07:00",
          "timezone": "Asia/Ho_Chi_Minh",
          "actor_account_id": "acc_01J...",
          "type": "AMEND",
          "reported_taken_at": "2026-12-15T08:30:00+07:00",
          "recorded_at": "2026-12-15T09:00:00Z",
          "target_event_id": "evt_01J...",
          "note": "Sửa lại giờ uống thực tế"
        }
      ],
      "pagination": {
        "limit": 20,
        "next_cursor": "MjAyNi0xMi0xNVQwOTowMDowMFo=",
        "has_more": true
      }
    },
    "message": "DOSE_HISTORY_FOUND"
  }
  ```
  > **Lưu ý:** `items[]` sắp xếp mới nhất trước; `target_event_id` chỉ có khi bản ghi là hiệu chỉnh (`AMEND`).

---

### 3.5. Tra cứu Kết quả Thao tác (`s38` — Operation Lookup)
Dùng khi app mất mạng ngay lúc gửi lệnh tạo/sửa/dừng lịch hoặc ghi nhận uống thuốc để kiểm tra server đã commit chưa trước khi thử lại.
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/operations/{operationId}`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`OPERATION_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "operation_status": "SUCCEEDED",
      "resource_scope": "MEDICATION",
      "command_type": "RECORD_DOSE_EVENT",
      "result": {
        "operation_id": "op_01J...",
        "operation_status": "SUCCEEDED",
        "profile_id": "prof_01J...",
        "occurrence_id": "occ_01J...",
        "event_id": "evt_01J...",
        "report_status": "CONFIRMED"
      },
      "created_at": "2026-12-15T01:03:11Z"
    },
    "message": "OPERATION_FOUND"
  }
  ```
  > **Lưu ý:** `resource_scope` có thể là `MEDICATION`, `HEALTH` hoặc `REPORT`. Chỉ tài khoản đã tạo operation mới xem được (sai tài khoản trả `404 RESOURCE_NOT_FOUND`).

---

## 4. Bảng Mã Lỗi Chuẩn Hóa của Module Thuốc (Medication Error Codes)

| Error Code | HTTP Status | Nguyên nhân | Hướng dẫn xử lý cho Frontend |
| :--- | :---: | :--- | :--- |
| `AUTH_REQUIRED` | 401 | Thiếu token Bearer hoặc token hết hạn. | Gọi API `POST /auth/session/restore` để làm mới token hoặc chuyển về màn hình đăng nhập. |
| `ACCESS_DENIED` | 403 | Tài khoản đăng nhập không phải là chủ sở hữu (owner) của `profileId`. | Hiển thị: *"Bạn không có quyền thao tác trên hồ sơ này."* |
| `RESOURCE_NOT_FOUND` | 404 | Không tìm thấy `profileId` hoặc `scheduleId`, hoặc schedule không thuộc profile này. | Hiển thị: *"Lịch thuốc hoặc hồ sơ không tồn tại."* Quay lại danh sách. |
| `VERSION_CONFLICT` | 409 | `expected_version` gửi lên khác với phiên bản thực tế trên server (do thiết bị khác đã sửa/dừng). | Hiển thị: *"Lịch thuốc đã được cập nhật ở nơi khác. Vui lòng tải lại dữ liệu mới nhất."* Gọi lại API GET Detail để sync. |
| `RESOURCE_STATE_CONFLICT` | 409 | Thao tác không hợp lệ với trạng thái hiện tại (ví dụ: cố gắng sửa hoặc dừng một lịch đã `STOPPED`). | Hiển thị: *"Lịch thuốc này đã dừng, không thể thao tác tiếp."* |
| `OPERATION_KEY_REUSED` | 409 | `Idempotency-Key` này đã từng được sử dụng trước đó nhưng với một payload nội dung khác. | Tạo một UUID mới cho `Idempotency-Key` và thử lại. |
| `VALIDATION_FAILED` | 422 | Thiếu tên thuốc, sai định dạng ngày/giờ (`local_times`, `start_date`), `end_date < start_date`, hoặc `expected_version <= 0`. | Hiển thị thông báo chi tiết trong trường `error.message` cho người dùng sửa form. |
| `INTERNAL_ERROR` | 500 | Lỗi xử lý cơ sở dữ liệu nội bộ. | Hiển thị: *"Hệ thống gián đoạn. Vui lòng thử lại sau giây lát."* |


---

# PHẦN 4: FLOW 04 (SỨC KHỎE & CHECK-IN) & FLOW 08 (NHẮC UỐNG & THIẾT BỊ)
*(Đối chiếu Prototype Flow 04: `s14`, `s15`, `s15-question`, `s15-ai-review`, `s15-measure`, `s29`, `s29-edit`, `s30`, `s31` và Flow 08: Local-First Reminders + Device Sync)*

Tất cả endpoint dưới đây đều nằm dưới prefix `/api/v1` và yêu cầu header `Authorization: Bearer <access_token>`.

## 1. Flow 04 — Phiên Check-in Sức khỏe AI (13 câu DB song ngữ `vi` / `en`, Server-Driven Batch + Single-Shot Gemini)
- Ngân hàng câu hỏi `v1` lưu động dưới PostgreSQL (`question_bank_versions` + `question_bank_questions` dạng `JSONB i18n`) gồm tổng **13 câu** chia 3 tầng:
  1. **6 câu Core (luôn hỏi):** `feeling`, `sleepHours`, `sleepQuality`, `activityMinutes`, `stress`, `symptom`. Ngày bình thường khỏe mạnh (`symptom: "none"`, ngủ đủ, không stress) sẽ dừng ngay sau batch Core (`ready_for_review: true`, **0ms, không gọi AI**).
  2. **1 câu Điều kiện bắt buộc:** `severity` (có sẵn rule `show_when` trong `anchor_questions[]` để Frontend tự ẩn/hiện khi `symptom != "none"`, server cũng tự kiểm và tự gỡ nếu user đổi về `"none"`).
  3. **6 câu Đào sâu thích ứng (chọn động theo từng ca — không giới hạn cứng `2` câu):** `symptomOnset`, `symptomContext`, `sleepDisruption`, `stressSource`, `hydrationNutrition`, `activityBarrier`. Ngay khi nhận xong nhóm câu Core qua **`POST .../answers/batch`** (hoặc `POST .../answers`), backend gọi **Gemini 1 lần duy nhất (`Single-Shot`, prompt `checkin-selector-v2`)** để chọn ra `0` đến tất cả câu phù hợp nhất tùy mức độ từng ca (kết thúc sớm trên ca nhẹ, hỏi đủ các mảng liên quan trên ca nhiều tín hiệu nặng đồng thời) và trả trọn mảng **`followup_questions[]`**.
- **Luồng khuyến nghị cho Frontend Mobile (chỉ 3–4 HTTP request, 0ms giữa từng câu):**
  1. **`POST /check-ins`** → nhận `session_id`, `version`, và `anchor_questions[]` (7 câu: 6 Core + `severity` kèm `show_when`) → render cục bộ trên máy không cần đợi mạng từng câu.
  2. **`POST /check-ins/{sessionId}/answers/batch`** → gửi 1 lần cả 6 (hoặc 7) câu Core → nhận `followup_questions[]` (rỗng nếu `ready_for_review: true`).
  3. *(Nếu `followup_questions[]` không rỗng)* Render cục bộ rồi gửi **`POST /check-ins/{sessionId}/answers/batch`** một lần nữa → nhận `ready_for_review: true`.
  4. **`POST /check-ins/{sessionId}/submit`** → chốt phiên và tạo `health_record`.
  *(API đơn lẻ `POST .../answers` vẫn giữ nguyên 100% để tương thích ngược và dùng khi user bấm sửa 1 câu ở màn Review `s15-ai-review`.)*
- **Đa ngôn ngữ:** Truyền `locale=vi` hoặc `locale=en` (query/body hoặc header `Accept-Language`). Đáp án lưu bằng mã code ổn định nên gọi `GET /check-ins/{sessionId}?locale=en` bất kỳ lúc nào vẫn giữ nguyên tiến độ.
- **Fallback an toàn:** Nếu thiếu key hoặc Gemini lỗi/429/timeout > `3s`, hệ thống tự chuyển sang `RULE_FALLBACK` theo **ưu tiên lâm sàng** (*Triệu chứng → Giấc ngủ → Căng thẳng*).

### 1.1. Tạo phiên Check-in mới (`s15` → `s15-question`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/check-ins`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>` *(khuyên dùng)*
  - `Content-Type: application/json`
- **Request Body (tùy chọn):**
  ```json
  {
    "locale": "vi"
  }
  ```
- **Response `201 Created` (`CHECKIN_SESSION_CREATED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "session_id": "chk_01J...",
      "profile_id": "prof_01J...",
      "questionnaire_version": "v1",
      "status": "DRAFT",
      "version": 1,
      "locale": "vi",
      "answered_count": 0,
      "total_active_questions": 6,
      "ready_for_review": false,
      "selector_source": "RULE",
      "next_question": {
        "question_id": "feeling",
        "tier": "CORE",
        "text_key": "ai_health.question_feeling",
        "input_type": "SINGLE_CHOICE",
        "prompt": "Hôm nay bạn cảm thấy thế nào?",
        "options": [
          { "code": "5", "numeric_value": 5, "label": "Rất khỏe" },
          { "code": "4", "numeric_value": 4, "label": "Ổn" },
          { "code": "2", "numeric_value": 2, "label": "Hơi mệt" },
          { "code": "1", "numeric_value": 1, "label": "Không khỏe" }
        ]
      },
      "anchor_questions": [
        { "question_id": "feeling", "tier": "CORE", "input_type": "SINGLE_CHOICE", "prompt": "..." },
        { "question_id": "sleepHours", "tier": "CORE", "input_type": "SINGLE_CHOICE", "unit": "hours", "prompt": "..." },
        { "question_id": "sleepQuality", "tier": "CORE", "input_type": "SINGLE_CHOICE", "prompt": "..." },
        { "question_id": "activityMinutes", "tier": "CORE", "input_type": "SINGLE_CHOICE", "unit": "minutes", "prompt": "..." },
        { "question_id": "stress", "tier": "CORE", "input_type": "SINGLE_CHOICE", "prompt": "..." },
        { "question_id": "symptom", "tier": "CORE", "input_type": "SINGLE_CHOICE", "prompt": "..." },
        {
          "question_id": "severity",
          "tier": "MANDATORY_FOLLOWUP",
          "input_type": "SINGLE_CHOICE",
          "prompt": "Mức độ khó chịu hôm nay như thế nào?",
          "options": [ ... ],
          "show_when": {
            "all_of": [{ "question_id": "symptom", "not_in": ["none"] }]
          }
        }
      ],
      "answers": []
    },
    "message": "CHECKIN_SESSION_CREATED"
  }
  ```

### 1.2. Xem lại / Khôi phục nháp Check-in (`s15-question`, `s15-ai-review`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/check-ins/{sessionId}?locale=vi`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`CHECKIN_SESSION_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "session_id": "chk_01J...",
      "profile_id": "prof_01J...",
      "questionnaire_version": "v1",
      "status": "DRAFT",
      "version": 2,
      "locale": "vi",
      "answered_count": 7,
      "total_active_questions": 10,
      "ready_for_review": false,
      "selector_source": "GEMINI",
      "ai_model_version": "gemini-flash-lite-latest",
      "prompt_version": "checkin-selector-v2",
      "next_question": {
        "question_id": "symptomOnset",
        "tier": "ADAPTIVE_FOLLOWUP",
        "text_key": "ai_health.question_symptom_onset",
        "input_type": "SINGLE_CHOICE",
        "prompt": "Biểu hiện này xuất hiện từ khi nào?",
        "options": [ ... ]
      },
      "anchor_questions": [ ... ],
      "followup_questions": [
        { "question_id": "symptomOnset", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] },
        { "question_id": "sleepDisruption", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] },
        { "question_id": "stressSource", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] }
      ],
      "answers": [
        { "question_id": "feeling", "prompt": "Hôm nay bạn cảm thấy thế nào?", "answer_code": "2", "numeric_value": 2, "answer_label": "Hơi mệt", "skipped": false }
      ]
    },
    "message": "CHECKIN_SESSION_FOUND"
  }
  ```

### 1.3. Gửi Batch Đáp án (`s15-question` — Khuyến nghị cho Mobile)
Dùng 1 request để lưu toàn bộ nhóm 6–7 câu Core (và kích hoạt Gemini Single-Shot trả `followup_questions[]`), sau đó dùng lại chính API này để lưu nhóm câu đào sâu.
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/check-ins/{sessionId}/answers/batch`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>` *(bắt buộc lưu ở máy để retry an toàn khi mất mạng)*
  - `Content-Type: application/json`
- **Request Body (Chặng 1 — Gửi nhóm Core + `severity` nếu có):**
  ```json
  {
    "expected_version": 1,
    "locale": "vi",
    "answers": [
      { "question_id": "feeling", "answer_code": "2", "skipped": false },
      { "question_id": "sleepHours", "answer_code": "4", "skipped": false },
      { "question_id": "sleepQuality", "answer_code": "2", "skipped": false },
      { "question_id": "activityMinutes", "answer_code": "0", "skipped": false },
      { "question_id": "stress", "answer_code": "5", "skipped": false },
      { "question_id": "symptom", "answer_code": "headache", "skipped": false },
      { "question_id": "severity", "answer_code": "4", "skipped": false }
    ]
  }
  ```
- **Response `200 OK` (`CHECKIN_ANSWER_RECORDED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_batch_01...",
      "session_id": "chk_01J...",
      "profile_id": "prof_01J...",
      "questionnaire_version": "v1",
      "status": "DRAFT",
      "version": 2,
      "locale": "vi",
      "answered_count": 7,
      "total_active_questions": 10,
      "ready_for_review": false,
      "selector_source": "GEMINI",
      "ai_model_version": "gemini-flash-lite-latest",
      "prompt_version": "checkin-selector-v2",
      "next_question": { "question_id": "symptomOnset", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] },
      "anchor_questions": [ ... ],
      "followup_questions": [
        { "question_id": "symptomOnset", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] },
        { "question_id": "sleepDisruption", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] },
        { "question_id": "stressSource", "tier": "ADAPTIVE_FOLLOWUP", "prompt": "...", "options": [ ... ] }
      ],
      "answers": [ ... ]
    },
    "message": "CHECKIN_ANSWER_RECORDED"
  }
  ```
- **Chặng 2 (nếu `followup_questions[]` không rỗng):** Gửi tiếp mảng `answers[]` của các câu đào sâu với `"expected_version": 2` → nhận lại `200 OK` với `"version": 3`, `"followup_questions": []`, `"ready_for_review": true`.
- **Tra cứu kết quả khi mất mạng (Flow 09 `s38`):** Nếu gửi `/answers` hoặc `/answers/batch` bị rớt mạng trước khi nhận phản hồi, gọi `GET /api/v1/operations/{operationId}` sẽ nhận `{ "operation_id", "session_id", "count", "version" }`. Frontend dựa vào đây để biết lệnh đã commit (và `version` mới), rồi gọi `GET /check-ins/{sessionId}` để đồng bộ đầy đủ `followup_questions[]` & `answers[]`.
- **Ràng buộc Batch:** Không gửi trùng `question_id` trong cùng 1 mảng `answers[]` (`422 VALIDATION_FAILED`).

### 1.4. Gửi hoặc sửa 1 đáp án đơn lẻ (`s15-question`, `s15-ai-review`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/check-ins/{sessionId}/answers`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "question_id": "symptom",
    "answer_code": "headache",
    "skipped": false,
    "expected_version": 6,
    "locale": "vi"
  }
  ```
  > *(Với câu nhập số: truyền `"numeric_value": 7.5` thay cho `answer_code`. Nếu `"skipped": true`, bỏ trống `answer_code` và `numeric_value`. Nếu sửa `symptom` thành `"none"`, server tự xóa `severity` và các câu đào sâu phụ thuộc.)*
- **Response `200 OK` (`CHECKIN_ANSWER_RECORDED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_ans_01...",
      "session_id": "chk_01J...",
      "profile_id": "prof_01J...",
      "questionnaire_version": "v1",
      "status": "DRAFT",
      "version": 7,
      "locale": "vi",
      "answered_count": 6,
      "total_active_questions": 7,
      "ready_for_review": false,
      "selector_source": "RULE",
      "next_question": {
        "question_id": "severity",
        "tier": "MANDATORY_FOLLOWUP",
        "prompt": "Mức độ khó chịu hôm nay như thế nào?",
        "options": [ ... ],
        "show_when": { "all_of": [{ "question_id": "symptom", "not_in": ["none"] }] }
      },
      "anchor_questions": [ ... ],
      "followup_questions": [ ... ],
      "answers": [ ... ]
    },
    "message": "CHECKIN_ANSWER_RECORDED"
  }
  ```

### 1.5. Xác nhận & Hoàn tất phiên Check-in (`s15-ai-review`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/check-ins/{sessionId}/submit`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 3,
    "reported_at": "2026-12-18T20:45:00+07:00",
    "locale": "vi"
  }
  ```
  > *(`reported_at` tùy chọn, mặc định `NOW()`, không vượt quá hiện tại + `5 phút`.)*
- **Response `201 Created` (`CHECKIN_SUBMITTED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "session_id": "chk_01J...",
      "profile_id": "prof_01J...",
      "status": "SUBMITTED",
      "session_version": 4,
      "health_record_id": "hrec_01J...",
      "record_version": 1,
      "reported_at": "2026-12-18T13:45:00Z",
      "answered_count": 10
    },
    "message": "CHECKIN_SUBMITTED"
  }
  ```
  - Nếu bỏ qua toàn bộ câu hỏi → `status: "SKIPPED"`, `health_record_id: null` (không chèn vào nguồn thống kê `health_records`).

---

## 2. Flow 04 — Số đo Nhập tay, Lịch sử & Hiệu chỉnh (`s15-measure`, `s14`, `s29`, `s29-edit`)

### 2.1. Tạo số đo nhập tay
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/health-records`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body (ví dụ Huyết áp):**
  ```json
  {
    "metric_type": "BLOOD_PRESSURE",
    "value_primary": 122,
    "value_secondary": 78,
    "unit": "mmHg",
    "recorded_for_at": "2026-12-18T07:30:00+07:00",
    "note": "Đo trước khi ăn sáng"
  }
  ```
- **4 cặp `(metric_type, unit)` & ngưỡng hợp lệ:**
  - `BLOOD_PRESSURE` (`mmHg`): `value_primary` (tâm thu `[50, 300]`), bắt buộc `value_secondary` (tâm trương `[30, 200]`), và **`value_primary > value_secondary`**.
  - `HEART_RATE` (`bpm`): `value_primary` `[25, 250]`.
  - `WEIGHT` (`kg`): `value_primary` `[1.0, 500.0]`.
  - `TEMPERATURE` (`°C`): `value_primary` `[30.0, 45.0]`.
- **Response `201 Created` (`HEALTH_MEASUREMENT_CREATED`):**
  ```json
  {
    "success": true,
    "data": {
      "id": "hrec_01J...",
      "operation_id": "op_01J...",
      "profile_id": "prof_01J...",
      "actor_account_id": "acc_01J...",
      "record_type": "MEASUREMENT",
      "metric_type": "BLOOD_PRESSURE",
      "value_primary": 122,
      "value_secondary": 78,
      "unit": "mmHg",
      "note": "Đo trước khi ăn sáng",
      "source": "SELF_REPORTED",
      "recorded_for_at": "2026-12-18T00:30:00Z",
      "version": 1,
      "created_at": "2026-12-18T00:31:00Z",
      "updated_at": "2026-12-18T00:31:00Z"
    },
    "message": "HEALTH_MEASUREMENT_CREATED"
  }
  ```
- Sai đơn vị trả `422 INVALID_METRIC_UNIT`; thời điểm tương lai quá 5 phút trả `422 FUTURE_TIMESTAMP_NOT_ALLOWED`.

### 2.2. Danh sách & Chi tiết kèm Revision (`s14`, `s29`)
- **Danh sách:** `GET /api/v1/profiles/{profileId}/health-records?record_type=MEASUREMENT&metric_type=BLOOD_PRESSURE&from=YYYY-MM-DD&to=YYYY-MM-DD&cursor=<opaque>&limit=20`
  - **Response `200 OK` (`HEALTH_RECORDS_FOUND`):**
    ```json
    {
      "success": true,
      "data": {
        "items": [
          {
            "id": "hrec_01J...",
            "profile_id": "prof_01J...",
            "actor_account_id": "acc_01J...",
            "record_type": "MEASUREMENT",
            "metric_type": "BLOOD_PRESSURE",
            "value_primary": 122,
            "value_secondary": 78,
            "unit": "mmHg",
            "source": "SELF_REPORTED",
            "recorded_for_at": "2026-12-18T00:30:00Z",
            "version": 1,
            "created_at": "2026-12-18T00:31:00Z",
            "updated_at": "2026-12-18T00:31:00Z"
          }
        ],
        "next_cursor": null,
        "has_more": false
      },
      "message": "HEALTH_RECORDS_FOUND"
    }
    ```
- **Chi tiết:** `GET /api/v1/profiles/{profileId}/health-records/{recordId}?locale=vi`
  - **Response `200 OK` (`HEALTH_RECORD_FOUND`):** Trả `HealthRecordItem` như trên, kèm `answers[]` (nếu `record_type: "CHECKIN"`) hoặc `revisions[]` (lịch sử sửa số đo nếu `record_type: "MEASUREMENT"`).

### 2.3. Hiệu chỉnh số đo tay (bảo tồn Revision gốc — `s29-edit`)
- **Method:** `PATCH`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/health-records/{recordId}`
- **Headers:** `Authorization: Bearer <access_token>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 1,
    "value_primary": 118,
    "value_secondary": 78,
    "reason": "Đo lại sau nghỉ 5 phút"
  }
  ```
- **Response `200 OK` (`HEALTH_MEASUREMENT_AMENDED`):** Trả `HealthRecordItem` với `"version": 2`, giá trị mới và mảng `revisions[]` lưu lại phiên bản cũ + `reason`. Sai `expected_version` trả `409 VERSION_CONFLICT`.

---

## 3. Flow 04 — Phân tích & Dữ liệu Biểu đồ (`s30`, `s31`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/analysis?period_days=30&end_date=YYYY-MM-DD&locale=vi`
- **Headers:** `Authorization: Bearer <access_token>`
- **`period_days` hợp lệ:** `3`, `7`, `30`, `60`, `90` (mặc định `30`).
- **Response `200 OK` (`HEALTH_ANALYSIS_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "prof_01J...",
      "locale": "vi",
      "timezone": "Asia/Ho_Chi_Minh",
      "period_days": 30,
      "from_date": "2026-11-19",
      "to_date": "2026-12-18",
      "coverage": {
        "total_days": 30,
        "answered_days": 5,
        "missing_days": 25,
        "checkin_count": 6,
        "skipped_count": 1
      },
      "summary_stats": {
        "avg_feeling": 3.4,
        "avg_sleep_hours": 6.2,
        "avg_sleep_quality": 3.0,
        "avg_activity_minutes": 20,
        "avg_stress": 3.2,
        "high_stress_days": 2,
        "symptom_with_high_stress_days": 1
      },
      "symptom_days": [
        { "symptom": "headache", "label": "Đau đầu", "days": 2 }
      ],
      "tracking_score": {
        "score": 68,
        "sleep_quality_score": 60,
        "activity_score": 66.7,
        "feeling_score": 68,
        "relaxation_score": 64,
        "available_components": 4,
        "total_components": 4,
        "is_demo_metric": true
      },
      "period_comparison": {
        "eligible": false,
        "min_required_days": 3,
        "current_answered_days": 5,
        "previous_answered_days": 1,
        "previous_sleep_avg": null,
        "sleep_delta_hours": null,
        "previous_feeling_avg": null,
        "feeling_delta": null
      },
      "daily_series": [
        {
          "date": "2026-12-18",
          "feeling": 4,
          "sleep_hours": 7,
          "sleep_quality": 4,
          "activity_minutes": 30,
          "stress": 2,
          "symptom": "none",
          "severity": null
        }
      ],
      "measurement_series": [
        {
          "metric_type": "BLOOD_PRESSURE",
          "unit": "mmHg",
          "count": 1,
          "avg_primary": 118,
          "min_primary": 118,
          "max_primary": 118,
          "points": [
            { "id": "hrec_01J...", "recorded_for_at": "2026-12-18T00:30:00Z", "value_primary": 118, "value_secondary": 78, "unit": "mmHg", "version": 2 }
          ]
        }
      ]
    },
    "message": "HEALTH_ANALYSIS_FOUND"
  }
  ```
- **Quy tắc dữ liệu chuẩn xác:** Dùng giá trị hợp lệ **mới nhất trong ngày** nếu 1 ngày check-in nhiều lần; ngày không có dữ liệu giữ `null` (không điền `0`). `period_comparison.eligible` chỉ là `true` khi **cả kỳ hiện tại lẫn kỳ trước đều có ≥ 3 ngày trả lời**.

---

## 4. Flow 08 — Cài đặt Nhắc uống & Đồng bộ Thiết bị (`Local-First`)

### 4.1. Xem Cấu hình Nhắc nhở (`s24`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reminder-preferences`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`REMINDER_PREFERENCE_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "prof_01J...",
      "account_id": "acc_01J...",
      "enabled": true,
      "lead_time_minutes": 10,
      "snooze_minutes": 10,
      "quiet_hours_start": null,
      "quiet_hours_end": null,
      "channels": ["LOCAL"],
      "version": 0,
      "is_default": true
    },
    "message": "REMINDER_PREFERENCE_FOUND"
  }
  ```

### 4.2. Cập nhật Cấu hình Nhắc nhở (`s25`)
- **Method:** `PUT`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reminder-preferences`
- **Headers:** `Authorization: Bearer <access_token>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "enabled": true,
    "lead_time_minutes": 15,
    "snooze_minutes": 10,
    "quiet_hours_start": "22:30",
    "quiet_hours_end": "06:30",
    "channels": ["LOCAL", "PUSH"],
    "expected_version": 0
  }
  ```
- **Response `200 OK` (`REMINDER_PREFERENCE_UPDATED`):**
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "prof_01J...",
      "account_id": "acc_01J...",
      "enabled": true,
      "lead_time_minutes": 15,
      "snooze_minutes": 10,
      "quiet_hours_start": "22:30",
      "quiet_hours_end": "06:30",
      "channels": ["LOCAL", "PUSH"],
      "version": 1,
      "is_default": false,
      "updated_at": "2026-12-18T09:00:00Z"
    },
    "message": "REMINDER_PREFERENCE_UPDATED"
  }
  ```

### 4.3. Đăng ký & Thu hồi Thiết bị (`s26`)
- **Đăng ký / Cập nhật thiết bị (`PUT /api/v1/devices/{deviceId}`):**
  - **Headers:** `Authorization: Bearer <access_token>`, `Content-Type: application/json`
  - **Request Body:**
    ```json
    {
      "platform": "ANDROID",
      "push_token": "fcm_token_xyz...",
      "locale": "vi",
      "timezone": "Asia/Ho_Chi_Minh",
      "notifications_enabled": true
    }
    ```
    > `platform` hợp lệ: `IOS` | `ANDROID` | `WEB`.
  - **Response `200 OK` (`DEVICE_REGISTERED`):**
    ```json
    {
      "success": true,
      "data": {
        "id": "reg_01J...",
        "account_id": "acc_01J...",
        "device_id": "postman-device-001",
        "platform": "ANDROID",
        "has_push_token": true,
        "locale": "vi",
        "timezone": "Asia/Ho_Chi_Minh",
        "notifications_enabled": true,
        "last_seen_at": "2026-12-18T09:05:00Z"
      },
      "message": "DEVICE_REGISTERED"
    }
    ```
- **Thu hồi thiết bị (`DELETE /api/v1/devices/{deviceId}`):**
  - **Headers:** `Authorization: Bearer <access_token>`
  - **Response `200 OK` (`DEVICE_REVOKED`):**
    ```json
    {
      "success": true,
      "data": {
        "device_id": "postman-device-001",
        "revoked": true
      },
      "message": "DEVICE_REVOKED"
    }
    ```


---

## 5. Bảng Mã Lỗi Chuẩn Hóa (Flow 04 & Flow 08)

| Error Code | HTTP | Nguyên nhân | Hướng dẫn xử lý Frontend |
| :--- | :---: | :--- | :--- |
| `VALIDATION_FAILED` | 422 | Thiếu trường bắt buộc, sai `period_days`, `systolic <= diastolic`, câu hỏi chưa được kích hoạt | Hiển thị thông báo chi tiết trong `error.message` |
| `INVALID_METRIC_UNIT` | 422 | Đơn vị không khớp `metric_type` (vd: `BLOOD_PRESSURE` phải dùng `mmHg`) | Khóa dropdown `unit` theo `metric_type` trên UI |
| `FUTURE_TIMESTAMP_NOT_ALLOWED` | 422 | `reported_at` / `recorded_for_at` vượt quá hiện tại > `5 phút` | Báo user chọn lại thời điểm hợp lệ |
| `VERSION_CONFLICT` | 409 | `expected_version` cũ hơn server (Check-in, Measurement, Reminder Preference) | Gọi lại `GET` để đồng bộ `version` mới nhất |
| `SESSION_ALREADY_FINALIZED` | 409 | Gửi `answers` vào phiên check-in đã `SUBMITTED` hoặc `SKIPPED` | Chuyển sang xem chi tiết hoặc tạo phiên mới |
| `OPERATION_KEY_REUSED` | 409 | Dùng lại `Idempotency-Key` cũ nhưng khác nội dung payload | Sinh UUID mới cho `Idempotency-Key` |
| `ACCESS_DENIED` / `RESOURCE_NOT_FOUND` | 403 / 404 | Không có quyền truy cập `profileId` hoặc bản ghi không tồn tại | Quay lại màn chọn hồ sơ `s03`/`s05` |


---

# PHẦN 5: FLOW 12 — BÁO CÁO AI & XUẤT PDF (`s32`, `s33`, `s34`, `s33-share`)

Tất cả endpoint dưới đây đều nằm dưới prefix `/api/v1` và yêu cầu header `Authorization: Bearer <access_token>`.

> **Luồng chạy nền & Kiểm chứng Y khoa:**
> 1. `POST .../reports` chốt toàn bộ số liệu + `source_ids` vào `ReportSnapshot` bất biến, lưu `report_jobs` (`QUEUED`) và trả ngay `202 Accepted` để app mobile không bị đơ chờ AI.
> 2. App poll `GET .../reports/{reportId}` mỗi `2`–`3` giây cho đến khi `status` chuyển `READY` (hoặc `FAILED`).
> 3. Worker nền gọi Gemini và chạy **4 lớp kiểm chứng** (đối chiếu số liệu, `source_ids`, định dạng 4 phần, từ ngữ an toàn) trước khi mở khóa `READY`.

## 1. Tạo Job Báo cáo AI (`s32` — `202 Accepted`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reports`
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Idempotency-Key: <UUID>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "period_days": 30,
    "end_date": "2026-12-15",
    "locale": "vi",
    "scope": { "health": true, "medication": true }
  }
  ```
- **Ràng buộc:** `period_days` thuộc `{3, 7, 30, 60, 90}`, `end_date <= hôm nay` (theo timezone hồ sơ), và `scope.health` bắt buộc `true`.
- **Response `202 Accepted` (`REPORT_GENERATION_ACCEPTED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "report_id": "rep_01J...",
      "profile_id": "prof_01J...",
      "status": "QUEUED",
      "period_days": 30,
      "from_date": "2026-11-16",
      "to_date": "2026-12-15",
      "locale": "vi"
    },
    "message": "REPORT_GENERATION_ACCEPTED"
  }
  ```

## 2. Danh sách, Chi tiết & Thử lại (`s32`, `s33`)

### 2.1. Danh sách Lịch sử Báo cáo (Cursor Pagination)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reports?cursor=<opaque>&limit=20`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`REPORTS_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "items": [
        {
          "report_id": "rep_01J...",
          "period_days": 30,
          "from_date": "2026-11-16",
          "to_date": "2026-12-15",
          "status": "READY",
          "default_locale": "vi",
          "include_health": true,
          "include_medication": true,
          "created_at": "2026-12-15T09:20:00Z",
          "completed_at": "2026-12-15T09:20:04Z"
        }
      ],
      "next_cursor": null,
      "has_more": false
    },
    "message": "REPORTS_FOUND"
  }
  ```

### 2.2. Chi tiết Báo cáo & Polling Trạng thái (`s33`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reports/{reportId}?locale=vi`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`REPORT_FOUND`):**
  - Trả `status`: `QUEUED` | `GENERATING` | `VALIDATING` | `READY` | `FAILED`.
  - Khi `READY`, trả đủ `snapshot`, `sections` (`cited_metrics`, `overview`, `signals_and_cooccurring_factors`, `tracking_plan`, `specialist_next_steps`), và `provenance` (`generation_source`, `model_version`, `prompt_version`, `schema_version`, `validation_result`, `source_ids`).
  - Hỗ trợ truyền `locale=en` để sinh thêm bản tiếng Anh từ cùng 1 `ReportSnapshot` gốc.
  - Khi `FAILED`, trả kèm `error_code` và `error_message` để app hiển thị nút Thử lại.

### 2.3. Thử lại Báo cáo Thất bại / Treo (`s34`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reports/{reportId}/retry`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>` *(tùy chọn)*
- **Request Body:** Không cần (`{}` hoặc rỗng).
- **Response `202 Accepted` (`REPORT_RETRY_ACCEPTED`):** Thử lại trên **cùng `report_id` và `ReportSnapshot`** nếu job bị `FAILED` hoặc treo quá `60s` (`status` chuyển về `QUEUED`). Nếu job đang `READY` hoặc đang chạy hợp lệ, trả `409 RETRY_NOT_ALLOWED`.

## 3. Tải file Báo cáo & Xuất PDF trên Mobile (`s33-share`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/reports/{reportId}/file?locale=vi`
- **Headers:** `Authorization: Bearer <access_token>`
- **Yêu cầu:** `status == "READY"` (nếu chưa xong trả `409 REPORT_NOT_READY`).
- **Response `200 OK` (`text/html; charset=utf-8`):** Tự chứa 100%, khổ A4 `@media print`, nhúng sẵn biểu đồ SVG. Trên React Native Expo, dùng trực tiếp để xuất file **`.pdf`**:
  ```ts
  const html = await api.getReportFileHTML(profileId, reportId, locale);
  const { uri } = await Print.printToFileAsync({ html });
  await Sharing.shareAsync(uri, { mimeType: 'application/pdf' });
  ```

## 4. Bảng Mã Lỗi Chuẩn Hóa (Flow 12)
| Error Code | HTTP | Nguyên nhân | Hướng dẫn xử lý cho Frontend |
| :--- | :---: | :--- | :--- |
| `VALIDATION_FAILED` | 422 | `period_days` không thuộc `{3,7,30,60,90}`, `end_date > hôm nay`, hoặc `scope.health != true` | Hiển thị thông báo chi tiết trong `error.message` |
| `REPORT_NOT_READY` | 409 | Gọi `/file` khi báo cáo chưa đạt trạng thái `READY` | Tiếp tục poll `GET /reports/{reportId}` |
| `RETRY_NOT_ALLOWED` | 409 | Gọi `/retry` khi báo cáo đang `READY` hoặc chưa quá hạn treo | Ẩn nút thử lại khi báo cáo đã hoàn tất |
| `OPERATION_KEY_REUSED` | 409 | Gửi trùng `Idempotency-Key` với payload khác ban đầu | Tạo UUID mới cho `Idempotency-Key` |
| `AUTH_REQUIRED` / `ACCESS_DENIED` / `RESOURCE_NOT_FOUND` | 401 / 403 / 404 | Token hết hạn hoặc không có quyền với `profileId`/`reportId` | Refresh session hoặc quay lại danh sách |

---

# PHẦN 6: FLOW 05, 06, 07 — GIA ĐÌNH, MỜI NGƯỜI THÂN & PHÂN QUYỀN CAREGIVER
*(Đối chiếu Prototype Flow 05: `s06`, `s07`, `s07-share`, `s08`, `s09`, `HM-POP-05`; Flow 06: `s05`, `s16`, `s12`, `s15`; Flow 07: `s17`, `s17-reduce`, `HM-POP-06`, `QA-02A`)*

> [!IMPORTANT] **Quy tắc cốt lõi của Flow 05–07:**
> 1. **1 chiều độc lập (`A → B`):** Cấp quyền cho B chăm sóc hồ sơ của A **không** tự động cho A xem hồ sơ của B.
> 2. **Bắt tay 2 bước (`PENDING` → `ACCEPTED` → `ACTIVATED`):** Người nhận B bấm Chấp nhận ở `s08` mới chỉ đưa lời mời sang `ACCEPTED` (chưa có quyền). Chủ hồ sơ A đối chiếu `claimed_by_name` / `claimed_by_email_masked` ở `s09` rồi bấm Kích hoạt thì `access_grants` (`ACTIVE`) mới có hiệu lực.
> 3. **5 cờ quyền (`GrantScopes`):** `{ "schedule", "medicine", "health", "write", "edit" }`. Bắt buộc bật ít nhất 1 quyền xem (`schedule`/`medicine`/`health`); nếu bật `write` hoặc `edit` thì bắt buộc bật `medicine` hoặc `health`.
> 4. **Bảo toàn lịch sử:** Caregiver ghi nhận uống thuốc/số đo sẽ lưu `actor_account_id = B` trên `profile_id = A`. Khi bị thu hồi (`REVOKED`) hoặc tự rời (`LEFT`), dữ liệu đã ghi vẫn giữ nguyên.

---

## 1. Flow 05 — Tổng quan Gia đình & Lời mời (`s06`, `s07`, `s08`, `s09`)

### 1.1. Lấy Tổng quan Gia đình (`s06`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/overview`
- **Headers:** `Authorization: Bearer <access_token>`
- **Request Body:** Không có.
- **Response `200 OK` (`FAMILY_OVERVIEW_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "shared_by_me": [
        {
          "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
          "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
          "profile_name": "Ngọc Mai",
          "owner_account_id": "11111111-1111-4111-8111-111111111111",
          "owner_name": "Ngọc Mai",
          "grantee_account_id": "22222222-2222-4222-8222-222222222222",
          "grantee_name": "Caregiver Minh",
          "grantee_email_masked": "c***@example.com",
          "direction": "OUTGOING",
          "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
          "status": "ACTIVE",
          "version": 1,
          "activated_at": "2026-12-28T09:00:00Z",
          "updated_at": "2026-12-28T09:00:00Z"
        }
      ],
      "shared_with_me": [],
      "sent_invitations": [
        {
          "invitation_id": "c06423db-d2b4-4351-a1b3-8d04cb4453fa",
          "invite_code": "HM-EAZARWQ7",
          "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
          "profile_name": "Ngọc Mai",
          "inviter_name": "Ngọc Mai",
          "recipient_name": "Minh",
          "recipient_email_masked": "c***@example.com",
          "claimed_by_name": "Caregiver Minh",
          "claimed_by_email_masked": "c***@example.com",
          "direction": "OUTGOING",
          "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
          "status": "ACCEPTED",
          "version": 2,
          "expires_at": "2027-01-04T09:00:00Z",
          "accepted_at": "2026-12-28T08:55:00Z",
          "created_at": "2026-12-28T08:50:00Z",
          "updated_at": "2026-12-28T08:55:00Z"
        }
      ],
      "received_invitations": []
    },
    "message": "FAMILY_OVERVIEW_FOUND"
  }
  ```
  > *(Ghi chú: `sent_invitations[]` và `received_invitations[]` chỉ trả các lời mời `PENDING` / `ACCEPTED` **còn hạn**. Khi `status == "ACCEPTED"`, chủ hồ sơ dùng `claimed_by_name` & `claimed_by_email_masked` để đối chiếu đúng người nhận ở màn `s09`.)*

---

### 1.2. Tạo Lời mời 2 bước (`s07` → `s07-share`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/family/invitations`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "recipient_name": "Minh",
    "recipient_email": "caregiver@example.com",
    "scopes": {
      "schedule": true,
      "medicine": true,
      "health": true,
      "write": true,
      "edit": false
    }
  }
  ```
- **Chi tiết trường Request:**
  | Trường | Kiểu | Bắt buộc | Quy tắc |
  | :--- | :---: | :---: | :--- |
  | `recipient_name` | `string` | Có | Tên gợi nhớ người nhận (`1–100` ký tự, không ký tự điều khiển) |
  | `recipient_email` | `string` | Có | Email thuần hợp lệ (`<= 255` bytes, domain có TLD `.`, không nhận dạng `"Tên <email>"` hay `@localhost`, không trùng email chủ hồ sơ). Email chưa có tài khoản vẫn trả `201 Created`. |
  | `scopes` | `object` | Có | 5 cờ boolean `{ schedule, medicine, health, write, edit }`. Phải bật `>= 1` quyền xem; nếu `write`/`edit` = `true` thì `medicine` hoặc `health` phải `true`. |
- **Response `201 Created` (`FAMILY_INVITATION_CREATED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "invitation": {
        "invitation_id": "c06423db-d2b4-4351-a1b3-8d04cb4453fa",
        "invite_code": "HM-EAZARWQ7",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "profile_name": "Ngọc Mai",
        "inviter_name": "Ngọc Mai",
        "recipient_name": "Minh",
        "recipient_email_masked": "c***@example.com",
        "direction": "OUTGOING",
        "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
        "status": "PENDING",
        "version": 1,
        "expires_at": "2027-01-04T09:00:00Z",
        "created_at": "2026-12-28T08:50:00Z",
        "updated_at": "2026-12-28T08:50:00Z"
      }
    },
    "message": "FAMILY_INVITATION_CREATED"
  }
  ```
- **Response lỗi thường gặp (`422 VALIDATION_FAILED`):**
  ```json
  {
    "success": false,
    "error": {
      "code": "VALIDATION_FAILED",
      "message": "validation failed: recipient_email must be a valid bare email address",
      "request_id": "req_01J...",
      "fields": { "recipient_email": "VALIDATION_FAILED" }
    }
  }
  ```

---

### 1.3. Tra cứu Lời mời theo `invite_code` (`s08` — Read-Only)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/invitations/{inviteCode}`
- **Headers:** `Authorization: Bearer <access_token>`
- **Request Body:** Không có.
- **Response `200 OK` (`FAMILY_INVITATION_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "invitation_id": "c06423db-d2b4-4351-a1b3-8d04cb4453fa",
      "invite_code": "HM-EAZARWQ7",
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "profile_name": "Ngọc Mai",
      "inviter_name": "Ngọc Mai",
      "recipient_name": "Minh",
      "recipient_email_masked": "c***@example.com",
      "direction": "INCOMING",
      "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
      "status": "PENDING",
      "version": 1,
      "expires_at": "2027-01-04T09:00:00Z",
      "created_at": "2026-12-28T08:50:00Z",
      "updated_at": "2026-12-28T08:50:00Z"
    },
    "message": "FAMILY_INVITATION_FOUND"
  }
  ```
- **Lỗi:** `403 ACCESS_DENIED` (người thứ 3 xem trộm mã) | `404 RESOURCE_NOT_FOUND` (sai mã) | `410 INVITATION_EXPIRED` (lời mời `PENDING` đã quá hạn).

---

### 1.4. Người nhận Chấp nhận Lời mời (`s08` + `HM-POP-05`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/invitations/{invitationId}/accept`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 1
  }
  ```
- **Response `200 OK` (`FAMILY_INVITATION_ACCEPTED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "invitation": {
        "invitation_id": "c06423db-d2b4-4351-a1b3-8d04cb4453fa",
        "invite_code": "HM-EAZARWQ7",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "profile_name": "Ngọc Mai",
        "recipient_name": "Minh",
        "recipient_email_masked": "c***@example.com",
        "claimed_by_name": "Caregiver Minh",
        "claimed_by_email_masked": "c***@example.com",
        "direction": "INCOMING",
        "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
        "status": "ACCEPTED",
        "version": 2,
        "expires_at": "2027-01-04T09:00:00Z",
        "accepted_at": "2026-12-28T08:55:00Z",
        "created_at": "2026-12-28T08:50:00Z",
        "updated_at": "2026-12-28T08:55:00Z"
      }
    },
    "message": "FAMILY_INVITATION_ACCEPTED"
  }
  ```

---

### 1.5. Người nhận Từ chối Lời mời (`s08`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/invitations/{invitationId}/decline`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:** `{ "expected_version": 1 }` *(hoặc `2` nếu từ chối sau khi đã accept)*
- **Response `200 OK` (`FAMILY_INVITATION_DECLINED`):** Trả `data.operation_id` và `data.invitation` với `"status": "DECLINED"`, `"resolved_at"`, `"version"` tăng thêm `1`.

---

### 1.6. Chủ hồ sơ Xác nhận & Kích hoạt Quyền (`s09`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/invitations/{invitationId}/activate`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 2
  }
  ```
- **Response `200 OK` (`FAMILY_GRANT_ACTIVATED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "invitation": {
        "invitation_id": "c06423db-d2b4-4351-a1b3-8d04cb4453fa",
        "invite_code": "HM-EAZARWQ7",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "profile_name": "Ngọc Mai",
        "recipient_name": "Minh",
        "recipient_email_masked": "c***@example.com",
        "claimed_by_name": "Caregiver Minh",
        "claimed_by_email_masked": "c***@example.com",
        "direction": "OUTGOING",
        "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
        "status": "ACTIVATED",
        "version": 3,
        "resolved_at": "2026-12-28T09:00:00Z"
      },
      "grant": {
        "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "profile_name": "Ngọc Mai",
        "owner_account_id": "11111111-1111-4111-8111-111111111111",
        "grantee_account_id": "22222222-2222-4222-8222-222222222222",
        "grantee_name": "Caregiver Minh",
        "grantee_email_masked": "c***@example.com",
        "direction": "OUTGOING",
        "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
        "status": "ACTIVE",
        "version": 1,
        "activated_at": "2026-12-28T09:00:00Z",
        "updated_at": "2026-12-28T09:00:00Z"
      }
    },
    "message": "FAMILY_GRANT_ACTIVATED"
  }
  ```

---

### 1.7. Chủ hồ sơ Hủy Lời mời (`s06`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/invitations/{invitationId}/cancel`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:** `{ "expected_version": 1 }` *(hoặc `2` nếu đang `ACCEPTED`)*
- **Response `200 OK` (`FAMILY_INVITATION_CANCELED`):** Trả `data.operation_id` và `data.invitation` với `"status": "CANCELED"`. Nếu đã `ACTIVATED` trước đó → `409 RESOURCE_STATE_CONFLICT`.

---

## 2. Flow 06 — Chế độ Xem Caregiver (`s05`, `s16`, `s12`, `s15`)

### 2.1. Danh sách Hồ sơ gồm cả Hồ sơ được chia sẻ (`s05`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`PROFILES_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "items": [
        {
          "profile_id": "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
          "owner_account_id": "22222222-2222-4222-8222-222222222222",
          "display_name": "Hồ sơ của Minh",
          "timezone": "Asia/Ho_Chi_Minh",
          "access_role": "OWNER"
        },
        {
          "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
          "owner_account_id": "11111111-1111-4111-8111-111111111111",
          "display_name": "Ngọc Mai",
          "timezone": "Asia/Ho_Chi_Minh",
          "access_role": "CAREGIVER",
          "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
          "grant_version": 1,
          "scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false }
        }
      ]
    },
    "message": "PROFILES_FOUND"
  }
  ```

### 2.2. Màn Hôm nay có Lọc Quyền Caregiver (`s16`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/profiles/{profileId}/today`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`TODAY_FOUND`):** Ngoài `items[]`, `health_summary`, `reminder_summary`, response trả thêm object **`shared_sections`**:
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "date": "2026-12-28",
      "timezone": "Asia/Ho_Chi_Minh",
      "shared_sections": {
        "schedule": true,
        "medicine": true,
        "health": true,
        "write": true,
        "edit": false
      },
      "items": [ ... ],
      "health_summary": { ... },
      "reminder_summary": { ... }
    },
    "message": "TODAY_FOUND"
  }
  ```
  > *(Nếu `medicine: false` hoặc `health: false`, server không truy vấn phần đó và trả danh sách rỗng/mặc định; Frontend dựa vào `shared_sections` để ẩn tab/nút tương ứng. Ghi/Sửa thuốc & sức khỏe dùng lại toàn bộ endpoint Flow 02–04; thiếu quyền `write`/`edit` trả `403 ACCESS_DENIED`.)*

---

## 3. Flow 07 — Quản lý Quyền, Thu hẹp, Thu hồi & Rời đi (`s17`, `s17-reduce`, `HM-POP-06`, `QA-02A`)

### 3.1. Chi tiết Grant & Lịch sử Thay đổi (`s17`)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/grants/{grantId}`
- **Headers:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (`FAMILY_GRANT_FOUND`):**
  ```json
  {
    "success": true,
    "data": {
      "grant": {
        "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "profile_name": "Ngọc Mai",
        "owner_account_id": "11111111-1111-4111-8111-111111111111",
        "owner_name": "Ngọc Mai",
        "grantee_account_id": "22222222-2222-4222-8222-222222222222",
        "grantee_name": "Caregiver Minh",
        "grantee_email_masked": "c***@example.com",
        "direction": "OUTGOING",
        "scopes": { "schedule": true, "medicine": true, "health": false, "write": false, "edit": false },
        "status": "ACTIVE",
        "version": 2,
        "activated_at": "2026-12-28T09:00:00Z",
        "updated_at": "2026-12-28T09:05:00Z"
      },
      "revisions": [
        {
          "revision_id": "rev_02...",
          "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
          "version": 2,
          "action": "REDUCED",
          "actor_account_id": "11111111-1111-4111-8111-111111111111",
          "previous_scopes": { "schedule": true, "medicine": true, "health": true, "write": true, "edit": false },
          "new_scopes": { "schedule": true, "medicine": true, "health": false, "write": false, "edit": false },
          "created_at": "2026-12-28T09:05:00Z"
        }
      ]
    },
    "message": "FAMILY_GRANT_FOUND"
  }
  ```

### 3.2. Thu hẹp quyền ngay lập tức (`s17-reduce`)
- **Method:** `PATCH`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/grants/{grantId}/reduce`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "expected_version": 1,
    "scopes": {
      "schedule": true,
      "medicine": true,
      "health": false,
      "write": false,
      "edit": false
    }
  }
  ```
  > *(Chỉ được giữ nguyên hoặc tắt bớt cờ; nếu bật thêm cờ mới sẽ trả `422 VALIDATION_FAILED`. Muốn cấp thêm quyền phải gửi lời mời mới ở `s07`.)*
- **Response `200 OK` (`FAMILY_GRANT_REDUCED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "grant": {
        "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
        "direction": "OUTGOING",
        "scopes": { "schedule": true, "medicine": true, "health": false, "write": false, "edit": false },
        "status": "ACTIVE",
        "version": 2,
        "updated_at": "2026-12-28T09:05:00Z"
      }
    },
    "message": "FAMILY_GRANT_REDUCED"
  }
  ```

### 3.3. Chủ hồ sơ Thu hồi quyền (`s17` + `HM-POP-06`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/grants/{grantId}/revoke`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:** `{ "expected_version": 2 }`
- **Response `200 OK` (`FAMILY_GRANT_REVOKED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "grant": {
        "grant_id": "943e34eb-4caa-473c-b236-d000da94c4c0",
        "direction": "OUTGOING",
        "scopes": { "schedule": false, "medicine": false, "health": false, "write": false, "edit": false },
        "status": "REVOKED",
        "version": 3,
        "revoked_at": "2026-12-28T09:10:00Z",
        "updated_at": "2026-12-28T09:10:00Z"
      }
    },
    "message": "FAMILY_GRANT_REVOKED"
  }
  ```

### 3.4. Caregiver Tự rời đi (`s17`)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/family/grants/{grantId}/leave`
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:** `{ "expected_version": 2 }`
- **Response `200 OK` (`FAMILY_GRANT_LEFT`):** Giống `/revoke`, với `"direction": "INCOMING"` và `"status": "LEFT"`.
- **Hiệu lực tức thì (`QA-02A`):** Ngay sau khi `REVOKED` hoặc `LEFT`, mọi request của Caregiver tới `/profiles/{profileId}/*` hoặc `/operations/{operationId}` của hồ sơ đó lập tức trả về:
  ```json
  {
    "success": false,
    "error": {
      "code": "ACCESS_DENIED",
      "message": "access denied for profile",
      "request_id": "req_01J..."
    }
  }
  ```

---

## 4. Bảng Mã Lỗi Chuẩn Hóa (Flow 05–07)
| Error Code | HTTP | Nguyên nhân | Hướng dẫn xử lý cho Frontend |
| :--- | :---: | :--- | :--- |
| `VALIDATION_FAILED` | 422 | Sai format `recipient_email`, `recipient_name`, `scopes`, `expected_version <= 0`, hoặc cố tăng quyền trong `/reduce` | Đọc `error.fields` (`recipient_email`, `recipient_name`, `invite_code`, `scopes`, `expected_version`) để hiển thị lỗi inline |
| `ACCESS_DENIED` | 403 | Không phải Owner/Recipient hợp lệ hoặc Grant vừa bị `REVOKED`/`LEFT` | Đá về danh sách hồ sơ `s05` và làm mới `GET /profiles` |
| `RESOURCE_NOT_FOUND` | 404 | `profileId`, `inviteCode`, `invitationId`, hoặc `grantId` không tồn tại | Hiển thị thông báo không tìm thấy |
| `VERSION_CONFLICT` | 409 | `expected_version` không khớp trạng thái mới nhất | Gọi lại `GET /family/overview` hoặc `GET /family/grants/{grantId}` |
| `RESOURCE_STATE_CONFLICT` | 409 | Thao tác sai trạng thái (vd: kích hoạt lời mời chưa `ACCEPTED`, hủy lời mời đã `ACTIVATED`) | Làm mới màn hình hiện tại |
| `OPERATION_KEY_REUSED` | 409 | Trùng `Idempotency-Key` với payload khác ban đầu | Tạo UUID mới |
| `INVITATION_EXPIRED` | 410 | Lời mời đã quá hạn `7 ngày` | Báo hết hạn và đề nghị chủ hồ sơ gửi lại lời mời mới |

---

# PHẦN 7: FLOW 11 — VIỆC CHĂM SÓC & BÀN GIAO (`internal/caretask`)
*(Đối chiếu Prototype Flow 11: `s40`, `s41`, `s42`, `s42-assign`, `s43`, `s44`, `s45`, `s46`, `s47`, `s48`, `POP16`, `POP17`)*

> [!IMPORTANT] **Quy tắc cốt lõi của Flow 11:**
> 1. **1 việc = 1 người nhận hiện hành (`current_assignee_account_id`).**
> 2. **Hoàn tất việc (`COMPLETED`) không tự tạo bản ghi thuốc hay số đo sức khỏe.**
> 3. **Quá hạn (`is_overdue`)** là nhãn tính động từ `due_at < NOW()` — không tự đổi `status`.
> 4. **Đa ngôn ngữ (`s47`):** Timeline `events[].summary` dịch động theo `?locale=vi|en` (hoặc `Accept-Language`).
> 5. **Không dùng background worker backend:** Mọi lệnh trả `200`/`201` ngay lập tức; nhắc việc `s48` là Local Notification trên máy.

## 1. Tạo việc chăm sóc (`s41`)
- **Method:** `POST` `/api/v1/profiles/{profileId}/care-tasks` *(Owner only)*
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <UUID>`, `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "title": "Gọi hỏi thăm mẹ",
    "note": "Hỏi thăm lịch nghỉ ngơi hôm nay",
    "due_at": "2027-01-05T09:00:00Z",
    "invited_assignee_account_id": "22222222-2222-4222-8222-222222222222"
  }
  ```
- **Response `201 Created` (`CARE_TASK_CREATED`):**
  ```json
  {
    "success": true,
    "data": {
      "operation_id": "op_01J...",
      "task": {
        "task_id": "tsk_01J...",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "profile_name": "Ngọc Mai",
        "creator_account_id": "11111111-1111-4111-8111-111111111111",
        "invited_assignee_account_id": "22222222-2222-4222-8222-222222222222",
        "title": "Gọi hỏi thăm mẹ",
        "note": "Hỏi thăm lịch nghỉ ngơi hôm nay",
        "due_at": "2027-01-05T09:00:00Z",
        "timezone": "Asia/Ho_Chi_Minh",
        "status": "PENDING_ACCEPTANCE",
        "is_overdue": false,
        "version": 1
      }
    },
    "message": "CARE_TASK_CREATED"
  }
  ```

## 2. Danh sách Việc, Bảng Gia đình & Chi tiết Timeline (`s40`, `s44`, `s42`, `s47`)
- **`GET /api/v1/care-tasks?profile_id=<uuid>&status=<status>&limit=50`** → `200 OK` (`CARE_TASKS_FOUND`): `{ "items": [ TaskItem... ] }`
- **`GET /api/v1/profiles/{profileId}/care-tasks/board`** *(Owner hoặc Caregiver có grant `ACTIVE`)* → `200 OK` (`CARE_TASK_BOARD_FOUND`):
  ```json
  {
    "success": true,
    "data": {
      "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "counts": { "pending_acceptance": 1, "assigned": 2, "needs_reassignment": 0, "completed": 3, "canceled": 0, "overdue": 0 },
      "items": [ ... ]
    },
    "message": "CARE_TASK_BOARD_FOUND"
  }
  ```
- **`GET /api/v1/care-tasks/{taskId}?locale=vi`** → `200 OK` (`CARE_TASK_FOUND`):
  ```json
  {
    "success": true,
    "data": {
      "task": { ... },
      "pending_handoff": null,
      "events": [
        {
          "event_id": "ev_01J...",
          "task_id": "tsk_01J...",
          "event_type": "TASK_CREATED",
          "actor_account_id": "11111111-1111-4111-8111-111111111111",
          "target_account_id": "22222222-2222-4222-8222-222222222222",
          "task_version": 1,
          "summary": "Đã tạo việc và gửi lời mời.",
          "created_at": "2026-12-29T09:00:00Z"
        }
      ]
    },
    "message": "CARE_TASK_FOUND"
  }
  ```

## 3. Vòng đời Việc (`s41`, `s42`, `s42-assign`, `s43`, `POP16`)
Tất cả dùng `Idempotency-Key: <UUID>` và `expected_version >= 1`:
- **Sửa việc (`PATCH /api/v1/care-tasks/{taskId}` — Owner):** `{ "expected_version": 2, "title": "...", "note": "...", "due_at": "..." }` → Đổi `title` hoặc `due_at` khi đang `ASSIGNED` sẽ **reset về `PENDING_ACCEPTANCE`** và vô hiệu bàn giao chờ (`200 OK` `CARE_TASK_UPDATED`).
- **Nhận việc (`POST /api/v1/care-tasks/{taskId}/accept` — Invitee):** `{ "expected_version": 1 }` → `200 OK` (`CARE_TASK_ACCEPTED`, `status: "ASSIGNED"`).
- **Từ chối (`POST /api/v1/care-tasks/{taskId}/decline` — Invitee):** `{ "expected_version": 1 }` → `200 OK` (`CARE_TASK_DECLINED`, `status: "NEEDS_REASSIGNMENT"`).
- **Phân công lại (`POST /api/v1/care-tasks/{taskId}/reassign` — Owner):** `{ "expected_version": 2, "invited_assignee_account_id": "<uuid>" }` → `200 OK` (`CARE_TASK_REASSIGNED`, `status: "PENDING_ACCEPTANCE"`).
- **Hoàn tất (`POST /api/v1/care-tasks/{taskId}/complete` — Current Assignee):** `{ "expected_version": 2 }` → `200 OK` (`CARE_TASK_COMPLETED`, `status: "COMPLETED"`, có `resolved_at`).
- **Hủy (`POST /api/v1/care-tasks/{taskId}/cancel` — Owner):** `{ "expected_version": 2 }` → `200 OK` (`CARE_TASK_CANCELED`, `status: "CANCELED"`, có `resolved_at`).

## 4. Bàn giao 2 chiều (`s45`, `s46`, `POP17`)
- **Gửi bàn giao (`POST /api/v1/care-tasks/{taskId}/handoffs` — Current Assignee A):**
  - Body: `{ "expected_version": 2, "to_account_id": "<uuid_B>", "note": "Bận họp" }`
  - Response `201 Created` (`CARE_TASK_HANDOFF_CREATED`): Trả `task` (**A vẫn là `current_assignee`**) + `handoff` (`status: "PENDING"`).
- **B Chấp nhận (`POST /api/v1/care-tasks/{taskId}/handoffs/{handoffId}/accept`):** `{ "expected_version": 2 }` → `200 OK` (`CARE_TASK_HANDOFF_ACCEPTED`, chuyển nguyên tử `current_assignee = B`, `task.version = 3`).
- **B Từ chối (`.../decline`) / A Hủy (`.../cancel`):** `{ "expected_version": 2 }` → `200 OK`, **A vẫn giữ trách nhiệm**.

## 5. Nhắc phối hợp (`s48`)
- **`GET /api/v1/care-tasks/reminder-preferences`** → `200 OK`
- **`PUT /api/v1/care-tasks/reminder-preferences`**:
  ```json
  { "invite_enabled": true, "due_enabled": true, "handoff_enabled": true, "quiet_hours_start": "22:00", "quiet_hours_end": "06:30" }
  ```

## 6. Mã lỗi Flow 11
`AUTH_REQUIRED (401)`, `ACCESS_DENIED (403)`, `RESOURCE_NOT_FOUND (404)`, `VERSION_CONFLICT (409)`, `RESOURCE_STATE_CONFLICT (409)`, `HANDOFF_ALREADY_PENDING (409)`, `OPERATION_KEY_REUSED (409)`, `ASSIGNEE_NOT_ELIGIBLE (422)`, `VALIDATION_FAILED (422)`.

---

# PHẦN 8: FLOW 10 — XUẤT DỮ LIỆU GỐC & XÓA TÀI KHOẢN (`internal/privacy`)
*(Đối chiếu Prototype Flow 10: `s19-data`, `s21`, `s21-status`, `s22`, `s22-status`, `POP13`, `POP14`)*

> [!IMPORTANT] **Quy tắc cốt lõi của Flow 10:**
> 1. **Chỉ Chủ tài khoản (`OWNER`)** được xuất dữ liệu gốc hoặc xóa tài khoản của chính mình (Caregiver bị chặn `403 ACCESS_DENIED`).
> 2. **Chỉ hỗ trợ định dạng `JSON`** (CSV chưa duyệt). Dữ liệu người khác nhập hộ chỉ ghi `authored_by_role` (`OWNER` / `CAREGIVER`), **không lộ email/token người thứ 3**.
> 3. **Xóa tài khoản trả `tracking_code` + `tracking_token` đúng 1 lần duy nhất** để theo dõi `s21-status` sau khi phiên bị khóa ngay lập tức (`0ms`).

## 1. Xuất dữ liệu gốc (`s22`, `POP14`, `s22-status`)
- **Tạo job (`POST /api/v1/privacy/exports` — `202 Accepted`):**
  ```json
  {
    "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
    "scope": "ALL",
    "format": "JSON",
    "locale": "vi",
    "from_date": "2026-12-01",
    "to_date": "2026-12-28"
  }
  ```
  - `scope`: `"ALL"` | `"MEDICATION"` | `"HEALTH"`.
  - Response `202 Accepted` (`PRIVACY_EXPORT_ACCEPTED`):
    ```json
    {
      "success": true,
      "data": {
        "operation_id": "op_01J...",
        "export_id": "exp_01J...",
        "profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "scope": "ALL",
        "format": "JSON",
        "locale": "vi",
        "from_date": "2026-12-01",
        "to_date": "2026-12-28",
        "status": "QUEUED",
        "medication_count": 0,
        "dose_event_count": 0,
        "health_record_count": 0
      },
      "message": "PRIVACY_EXPORT_ACCEPTED"
    }
    ```
- **Danh sách job (`GET /api/v1/privacy/exports`)** → `200 OK` (`{ "items": [ ExportItem... ] }` — không trả nội dung file khi polling).
- **Chi tiết job (`GET /api/v1/privacy/exports/{exportId}`)** → `200 OK` (`PRIVACY_EXPORT_FOUND`).
- **Tải file (`GET /api/v1/privacy/exports/{exportId}/download`):**
  - Chưa xong → `409 EXPORT_NOT_READY`; quá hạn `72h` hoặc đã bị thu hồi → `410 EXPORT_EXPIRED`.
  - Thành công → `200 OK` (`application/json; charset=utf-8`, header `X-Content-SHA256`), body gồm: `manifest` (có `notes` song ngữ `vi`/`en`), `medications[]`, `dose_events[]`, `health_records[]`, `checkin_answers[]`, `health_revisions[]`.

## 2. Yêu cầu Xóa tài khoản (`s21`, `POP13`, `s21-status`)
- **Xem tác động (`GET /api/v1/privacy/deletion-impact`):** → `200 OK` (`DELETION_IMPACT_FOUND`):
  ```json
  {
    "success": true,
    "data": {
      "owned_profiles_count": 1,
      "active_grants_count": 1,
      "open_invites_count": 0,
      "active_exports_count": 0,
      "assigned_tasks_count": 1,
      "requires_password": true,
      "confirm_phrase_needed": false,
      "unsynced_warning": true
    },
    "message": "DELETION_IMPACT_FOUND"
  }
  ```
- **Gửi yêu cầu xóa (`POST /api/v1/privacy/deletion-requests` — `202 Accepted`):**
  - Body (tài khoản mật khẩu): `{ "password": "StrongPassword1!" }`
  - Body (tài khoản Google-only): `{ "confirm_phrase": "DELETE" }`
  - Response `202 Accepted` (`DELETION_REQUEST_ACCEPTED`):
    ```json
    {
      "success": true,
      "data": {
        "operation_id": "op_01J...",
        "request_id": "del_01J...",
        "tracking_code": "DEL-AB12CD34",
        "tracking_token": "<plaintext-tra-1-lan-duy-nhat>",
        "status": "RECEIVED",
        "stores": { "account": "PROCESSED", "health": "PENDING", "files": "PROCESSED" },
        "requested_at": "2026-12-29T09:00:00Z"
      },
      "message": "DELETION_REQUEST_ACCEPTED"
    }
    ```
- **Theo dõi tiến độ sau khi phiên bị khóa (`POST /api/v1/privacy/deletion-requests/status` — Public, Rate-limited):**
  - Body: `{ "tracking_code": "DEL-AB12CD34", "tracking_token": "<plaintext>" }`
  - Response `200 OK` (`DELETION_STATUS_FOUND`): `{ "tracking_code", "status", "stores": { "account", "health", "files" }, "requested_at", "updated_at", "completed_at" }` *(0% PII)*. Sai mã/token đều trả `404 RESOURCE_NOT_FOUND`.

## 3. Mã lỗi Flow 10
`AUTH_REQUIRED (401)`, `REAUTH_FAILED (401)`, `ACCESS_DENIED (403)`, `RESOURCE_NOT_FOUND (404)`, `CONCURRENT_EXPORT_LIMIT (409)`, `EXPORT_NOT_READY (409)`, `DELETION_ALREADY_REQUESTED (409)`, `OPERATION_KEY_REUSED (409)`, `EXPORT_EXPIRED (410)`, `VALIDATION_FAILED (422)`.


---

## Phần 9: Flow 13 — Family Plus Billing, Quản lý & Khôi phục gói (`s35`, `s35-checkout`, `s36`, `s36-restore`, `ops06`)

> **Nguyên tắc bắt buộc (`HM-FLOW-13`):**
> - **Thanh toán ≠ Xác minh ≠ Quyền lợi ≠ Quyền dữ liệu sức khỏe.** Mua Family Plus **không** tạo `access_grants` xem hồ sơ người thân; hết hạn gói **không** xóa dữ liệu gốc, **không** khóa tính năng cơ bản hoặc xuất dữ liệu gốc (Flow 10).
> - **Chuẩn envelope toàn cục:** Mọi response thành công có dạng `{ "success": true, "data": {...}, "message": "SUCCESS" }`. Mọi response lỗi có dạng `{ "success": false, "error": { "code": "...", "message": "...", "request_id": "...", "fields": {...} } }`.
> - **Flow 12 (`POST /api/v1/profiles/:profileId/reports`):** hỗ trợ thêm trường tùy chọn `"template": "STANDARD" | "FAMILY_PLUS"` (mặc định `"STANDARD"` miễn phí). Nếu gửi `"FAMILY_PLUS"` mà chủ hồ sơ chưa có quyền lợi Plus → trả `403 ENTITLEMENT_REQUIRED` để FE điều hướng sang `s35`.
> - **Sandbox Simulator:** chỉ bật khi biến môi trường `BILLING_ENABLE_SANDBOX_SIMULATOR=true` (mặc định tắt trên Production). Hai kênh `APPLE_APP_STORE` / `GOOGLE_PLAY` trả `503 CHANNEL_NOT_CONFIGURED` cho tới khi gắn credentials thật.

### 9.1. `GET /api/v1/billing/offers?locale=vi` (`s35`)
- **Auth:** `Authorization: Bearer <access_token>`
- **Query params:** `locale` (`vi` | `en`, tùy chọn — mặc định đọc `Accept-Language` hoặc `vi`).
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "catalog_available": true,
    "locale": "vi",
    "items": [
      {
        "offer_id": "b7c2f3f0-8a1e-4b3a-9e0e-1234567890ab",
        "code": "family_plus_monthly",
        "billing_period": "MONTHLY",
        "price_minor": 59000,
        "currency": "VND",
        "title": "Family Plus · Hàng tháng",
        "features": [
          "Báo cáo nâng cao Family Plus",
          "Mẫu tổng hợp mở rộng cho gia đình",
          "Giữ nguyên toàn bộ tính năng cơ bản và xuất dữ liệu gốc"
        ],
        "feature_codes": ["REPORT_TEMPLATE_FAMILY_PLUS"],
        "version": 1
      },
      {
        "offer_id": "c8d3e4f1-9b2f-4c4b-af1f-2345678901bc",
        "code": "family_plus_yearly",
        "billing_period": "YEARLY",
        "price_minor": 590000,
        "currency": "VND",
        "title": "Family Plus · Hàng năm",
        "features": [
          "Báo cáo nâng cao Family Plus",
          "Mẫu tổng hợp mở rộng cho gia đình",
          "Tiết kiệm 2 tháng so với gói hàng tháng"
        ],
        "feature_codes": ["REPORT_TEMPLATE_FAMILY_PLUS"],
        "version": 1
      }
    ],
    "core_notice": "Các tính năng cơ bản (lịch thuốc, ghi nhận sức khỏe, chia sẻ gia đình theo quyền và xuất dữ liệu gốc) luôn miễn phí và tách biệt khỏi Family Plus."
  },
  "message": "SUCCESS"
}
```
*(Nếu `catalog_available: false` → màn `s35` hiển thị "Chưa khả dụng", **không** tự điền giá `0 đ` hay giá cũ).*

### 9.2. `GET /api/v1/billing/entitlement` (`s35`, `s36`, Flow 12)
- **Auth:** `Authorization: Bearer <access_token>`
- **Response `200 OK` (Khi chưa có gói — `FREE`):**
```json
{
  "success": true,
  "data": {
    "has_active_plus": false,
    "effective_status": "FREE",
    "feature_codes": [],
    "server_time": "2026-12-30T03:01:00Z"
  },
  "message": "SUCCESS"
}
```
- **Response `200 OK` (Khi đang có gói — `ACTIVE`):**
```json
{
  "success": true,
  "data": {
    "has_active_plus": true,
    "effective_status": "ACTIVE",
    "feature_codes": ["REPORT_TEMPLATE_FAMILY_PLUS"],
    "subscription": {
      "subscription_id": "11111111-2222-4333-8444-555555555555",
      "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "offer_code": "family_plus_monthly",
      "channel": "SANDBOX_SIMULATOR",
      "external_subscription_id": "SUB-SBX-1234ABCD",
      "is_sandbox": true,
      "status": "ACTIVE",
      "auto_renew": true,
      "current_period_start": "2026-12-30T03:00:00Z",
      "current_period_end": "2027-01-29T03:00:00Z",
      "version": 1,
      "updated_at": "2026-12-30T03:00:00Z"
    },
    "server_time": "2026-12-30T03:01:00Z"
  },
  "message": "SUCCESS"
}
```
*(Giá trị `effective_status`: `FREE`, `PENDING_VERIFICATION`, `ACTIVE`, `CANCEL_SCHEDULED`, `GRACE_PERIOD`, `EXPIRED`, `REFUNDED`, `REVOKED`. Luôn dùng `server_time` thay vì giờ máy client.)*

### 9.3. `POST /api/v1/billing/sandbox/checkout-token` (chỉ bật khi `BILLING_ENABLE_SANDBOX_SIMULATOR=true`)
- **Mục đích:** Mô phỏng sheet thanh toán native (`s35-checkout`) trả về `receipt` đã ký HMAC-SHA256 cho FE & QA test full luồng mà chưa cần key Apple/Google.
- **Auth:** `Authorization: Bearer <access_token>`
- **Request:**
```json
{
  "offer_code": "family_plus_monthly",
  "external_subscription_id": "SUB-SBX-OPTIONAL",
  "external_tx_id": "TX-SBX-OPTIONAL",
  "outcome": "VERIFIED"
}
```
*(`outcome`: `VERIFIED` mặc định | `PENDING` | `REVOKED`.)*
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "channel": "SANDBOX_SIMULATOR",
    "offer_code": "family_plus_monthly",
    "offer_version": 1,
    "external_subscription_id": "SUB-SBX-1234ABCD",
    "external_tx_id": "TX-SBX-5678EFGH",
    "outcome": "VERIFIED",
    "receipt": "<base64url-payload>.<hmac-sha256-hex>",
    "expires_hint": "2027-01-29T03:00:00Z"
  },
  "message": "SUCCESS"
}
```

### 9.4. `POST /api/v1/billing/purchases/verify` (`s35-checkout` → `s36`)
- **Auth:** `Authorization: Bearer <access_token>`
- **Headers:** `Content-Type: application/json`, `Idempotency-Key: <unique-key>` *(khuyến nghị)*
- **Request:**
```json
{
  "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
  "offer_code": "family_plus_monthly",
  "offer_version": 1,
  "channel": "SANDBOX_SIMULATOR",
  "receipt": "<signed-store-receipt>",
  "external_subscription_id": "SUB-SBX-1234ABCD",
  "external_tx_id": "TX-SBX-5678EFGH"
}
```
*(Ghi chú: `beneficiary_profile_id` bắt buộc thuộc quyền chủ hồ sơ `owner`; người thân `caregiver` không thể mua gói đứng tên hồ sơ người khác. Khi dùng kênh quốc tế `channel: "STRIPE"`, truyền `receipt` là Stripe `PaymentIntent` ID `pi_...` hoặc `Subscription` ID `sub_...` — backend gọi trực tiếp Stripe API để xác thực trước khi kích hoạt.)*
- **Response `200 OK` (Xác minh xong — `ACTIVE`):**
```json
{
  "success": true,
  "data": {
    "operation_id": "pm-bill-verify-TX-SBX-5678EFGH",
    "entitlement": {
      "has_active_plus": true,
      "effective_status": "ACTIVE",
      "feature_codes": ["REPORT_TEMPLATE_FAMILY_PLUS"],
      "subscription": {
        "subscription_id": "11111111-2222-4333-8444-555555555555",
        "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "offer_code": "family_plus_monthly",
        "channel": "SANDBOX_SIMULATOR",
        "external_subscription_id": "SUB-SBX-1234ABCD",
        "is_sandbox": true,
        "status": "ACTIVE",
        "auto_renew": true,
        "current_period_start": "2026-12-30T03:00:00Z",
        "current_period_end": "2027-01-29T03:00:00Z",
        "version": 2,
        "updated_at": "2026-12-30T03:00:05Z"
      },
      "server_time": "2026-12-30T03:00:05Z"
    },
    "subscription": {
      "subscription_id": "11111111-2222-4333-8444-555555555555",
      "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "offer_code": "family_plus_monthly",
      "channel": "SANDBOX_SIMULATOR",
      "external_subscription_id": "SUB-SBX-1234ABCD",
      "is_sandbox": true,
      "status": "ACTIVE",
      "auto_renew": true,
      "current_period_start": "2026-12-30T03:00:00Z",
      "current_period_end": "2027-01-29T03:00:00Z",
      "version": 2,
      "updated_at": "2026-12-30T03:00:05Z"
    }
  },
  "message": "SUCCESS"
}
```
- **Response `202 Accepted` (Chờ xác minh — `PENDING_VERIFICATION`):**
  Cùng cấu trúc JSON như trên nhưng `subscription.status = "PENDING_VERIFICATION"`, `entitlement.has_active_plus = false`, `entitlement.feature_codes = []`. FE hiển thị nút *"Kiểm tra trạng thái xác minh"* trên `s36`.

### 9.5. `POST /api/v1/billing/subscriptions/cancel-renewal` (`s36` + popup `cancelRenewal`)
- **Auth:** `Authorization: Bearer <access_token>`
- **Headers:** `Content-Type: application/json`, `Idempotency-Key: <unique-key>`
- **Request:**
```json
{
  "expected_version": 2
}
```
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "operation_id": "pm-bill-cancel-SUB-SBX-1234ABCD",
    "entitlement": {
      "has_active_plus": true,
      "effective_status": "CANCEL_SCHEDULED",
      "feature_codes": ["REPORT_TEMPLATE_FAMILY_PLUS"],
      "subscription": {
        "subscription_id": "11111111-2222-4333-8444-555555555555",
        "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
        "offer_code": "family_plus_monthly",
        "channel": "SANDBOX_SIMULATOR",
        "external_subscription_id": "SUB-SBX-1234ABCD",
        "is_sandbox": true,
        "status": "CANCEL_SCHEDULED",
        "auto_renew": false,
        "current_period_start": "2026-12-30T03:00:00Z",
        "current_period_end": "2027-01-29T03:00:00Z",
        "version": 3,
        "updated_at": "2026-12-30T03:05:00Z"
      },
      "server_time": "2026-12-30T03:05:00Z"
    },
    "subscription": {
      "subscription_id": "11111111-2222-4333-8444-555555555555",
      "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
      "offer_code": "family_plus_monthly",
      "channel": "SANDBOX_SIMULATOR",
      "external_subscription_id": "SUB-SBX-1234ABCD",
      "is_sandbox": true,
      "status": "CANCEL_SCHEDULED",
      "auto_renew": false,
      "current_period_start": "2026-12-30T03:00:00Z",
      "current_period_end": "2027-01-29T03:00:00Z",
      "version": 3,
      "updated_at": "2026-12-30T03:05:00Z"
    }
  },
  "message": "SUCCESS"
}
```
*(Tắt gia hạn **không** hoàn tiền và **không** cắt quyền giữa kỳ.)*

### 9.6. `POST /api/v1/billing/purchases/restore` (`s36-restore`)
- **Auth:** `Authorization: Bearer <access_token>`
- **Request:**
```json
{
  "beneficiary_profile_id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
  "channel": "SANDBOX_SIMULATOR",
  "receipt": "<signed-store-receipt>",
  "external_subscription_id": "SUB-SBX-1234ABCD"
}
```
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "result": "RESTORED",
    "entitlement": {
      "has_active_plus": true,
      "effective_status": "CANCEL_SCHEDULED",
      "feature_codes": ["REPORT_TEMPLATE_FAMILY_PLUS"],
      "subscription": { "...": "..." },
      "server_time": "2026-12-30T03:10:00Z"
    },
    "subscription": { "...": "..." }
  },
  "message": "SUCCESS"
}
```
*(`data.result` luôn là 1 trong 4 kết quả tường minh: `RESTORED` | `NO_VALID_PURCHASE` | `BINDING_CONFLICT` | `PENDING_VERIFICATION`. Với gói Năm, thời hạn luôn neo theo ngày mua gốc `issued_at + 365 ngày` — Restore không kéo dài hạn dùng.)*

### 9.7. `GET /api/v1/billing/transactions?limit=20` (`s36`)
- **Auth:** `Authorization: Bearer <access_token>`
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "items": [
      {
        "transaction_id": "uuid",
        "subscription_id": "11111111-2222-4333-8444-555555555555",
        "offer_id": "b7c2f3f0-8a1e-4b3a-9e0e-1234567890ab",
        "offer_code": "family_plus_monthly",
        "channel": "SANDBOX_SIMULATOR",
        "is_sandbox": true,
        "external_subscription_id": "SUB-SBX-1234ABCD",
        "actor_account_id": "user-uuid",
        "external_tx_id": "TX-SBX-5678EFGH",
        "tx_type": "PURCHASE",
        "status": "VERIFIED",
        "amount_minor": 59000,
        "currency": "VND",
        "note": "",
        "occurred_at": "2026-12-30T03:00:00Z",
        "created_at": "2026-12-30T03:00:05Z"
      }
    ]
  },
  "message": "SUCCESS"
}
```
*(`tx_type`: `PURCHASE`, `RENEWAL`, `CANCEL_RENEWAL`, `REFUND`, `REVOKE`, `RECONCILE`. Không bao giờ trả `receipt_hash` hay raw receipt.)*

### 9.8. `POST /api/v1/billing/webhooks/:channel` (Server-to-Server)
- **Public endpoint** (IP rate-limited).
  - Với `SANDBOX_SIMULATOR`: bắt buộc header `X-Billing-Signature` hợp lệ.
  - Với `STRIPE`: bắt buộc header `Stripe-Signature` (HMAC-SHA256 + cửa sổ chống replay **5 phút**). Hỗ trợ event `payment_intent.succeeded`, `invoice.paid`, `charge.refunded`, `customer.subscription.deleted`.
- **Request (`SANDBOX_SIMULATOR`):**
```json
{
  "external_subscription_id": "SUB-SBX-1234ABCD",
  "external_tx_id": "WH-REF-001",
  "tx_type": "REFUND",
  "occurred_at": "2026-12-30T04:00:00Z"
}
```
*(`tx_type`: `PURCHASE`, `RENEWAL`, `CANCEL_RENEWAL`, `REFUND`, `REVOKE`.)*
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "event_type": "REFUND",
    "result": "PROCESSED"
  },
  "message": "SUCCESS"
}
```
*(`result`: `PROCESSED` | `IGNORED_DUPLICATE` | `IGNORED_STALE`. Event cũ đến muộn **không** hồi sinh gói đã `REFUNDED`/`REVOKED` và **không** ghi dòng tiền giả vào sổ cái.)*

### 9.9. `GET /api/v1/billing/ops/transactions?is_sandbox=false&limit=20` (`ops06`, role `FINANCE` hoặc `SUPPORT`)
- **Auth:** `Authorization: Bearer <access_token>` (kiểm tra `users.system_role` ∈ `{FINANCE, SUPPORT}` từ `UserStatusCache`; user thường nhận `403 ACCESS_DENIED`).
- **Response `200 OK`:** Cùng cấu trúc `data.items` như mục `9.7`. Dùng `?is_sandbox=false` để Finance đối soát doanh thu thực không lẫn giao dịch sandbox.

### 9.10. `POST /api/v1/billing/ops/reconcile` (`ops06`, chỉ role `FINANCE`)
- **Auth:** `Authorization: Bearer <access_token>` (kiểm tra `users.system_role === "FINANCE"` từ `UserStatusCache`; role khác nhận `403 ACCESS_DENIED`).
- **Request:**
```json
{
  "subscription_id": "11111111-2222-4333-8444-555555555555",
  "target_status": "REFUNDED",
  "note": "Confirmed refund on store ledger",
  "expected_version": 3
}
```
*(`target_status`: `ACTIVE` | `REFUNDED` | `PENDING_VERIFICATION`.)*
- **Response `200 OK`:** Trả về `SubscriptionView` đã cập nhật và ghi thêm 1 dòng audit `RECONCILE` (`amount_minor = 0`, `actor_account_id = finance_user_id`) vào sổ cái bất biến.

### 9.11. Tích hợp Flow 12 (`POST /api/v1/profiles/:profileId/reports`)
- **Request bổ sung trường tùy chọn `template`:**
```json
{
  "period_days": 7,
  "locale": "vi",
  "template": "FAMILY_PLUS",
  "scope": { "health": true, "medication": false }
}
```
- `template` bỏ trống hoặc `"STANDARD"` → miễn phí bình thường (`202 Accepted`).
- `template: "FAMILY_PLUS"` khi chủ hồ sơ chưa có Family Plus → **`403 Forbidden`**:
```json
{
  "success": false,
  "error": {
    "code": "ENTITLEMENT_REQUIRED",
    "message": "Family Plus entitlement is required for this report template",
    "request_id": "..."
  }
}
```

### 9.12. Bảng mã lỗi Flow 13
| HTTP | `error.code` | Ý nghĩa & Hành động gợi ý cho FE |
| :--- | :--- | :--- |
| `401` | `AUTH_REQUIRED` | Chưa đăng nhập / JWT hết hạn. |
| `401` | `INVALID_RECEIPT` | Chữ ký receipt/webhook không hợp lệ hoặc sai payload → **không** báo đã mua. |
| `403` | `ACCESS_DENIED` | Không phải chủ hồ sơ `beneficiary_profile_id` hoặc thiếu role `FINANCE`/`SUPPORT` trên `ops06`. |
| `403` | `ENTITLEMENT_REQUIRED` | *(Flow 12)* Chọn `template: "FAMILY_PLUS"` khi chưa có Plus → điều hướng sang `s35`. |
| `404` | `RESOURCE_NOT_FOUND` | Không tìm thấy `offer_code` hoặc subscription. |
| `409` | `OFFER_CHANGED` | Giá/version gói đã đổi → gọi lại `GET /billing/offers` cho user xem lại trước khi mua. |
| `409` | `BINDING_CONFLICT` | Subscription đã gắn với tài khoản HealMata khác → không tự chuyển gói. |
| `409` | `VERSION_CONFLICT` | `expected_version` cũ → refresh `GET /billing/entitlement`. |
| `409` | `RESOURCE_STATE_CONFLICT` | Tài khoản đang có 1 gói Family Plus khác còn hiệu lực. |
| `409` | `OPERATION_KEY_REUSED` | Tái sử dụng `Idempotency-Key` với payload khác. |
| `422` | `VALIDATION_FAILED` | Thiếu hoặc sai định dạng field (kèm `error.fields`). |
| `503` | `CHANNEL_NOT_CONFIGURED` | Kênh `APPLE_APP_STORE` / `GOOGLE_PLAY` chưa cấu hình key hoặc `SANDBOX_SIMULATOR` đang tắt trên Production. |


---

## Phần 10: Flow 14 & Flow 15 — Chọn bác sĩ, Đặt lịch, Đổi/Hủy & Hoàn tiền (`s49` → `s58`)

> **Nguyên tắc bắt buộc (`HM-FLOW-14` & `HM-FLOW-15`):**
> - **Hold ≠ Confirmed, Paid ≠ Confirmed.** `hold_expires_at` (5 phút) và `cancel_cutoff_hours` (2 giờ) tính theo **giờ server**.
> - **Cổng thanh toán quốc tế thống nhất:** **Stripe (Credit/Debit Card)** điều khiển bằng `PAYMENT_GATEWAY=STRIPE` (khi go-live điền `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET`). Khi dev/staging đặt `PAYMENT_GATEWAY=SANDBOX` (mặc định) để test toàn bộ luồng mà không cần key ngoài.
> - **Không có rating giả** trên danh mục bác sĩ (`doctors`).

### 10.1. `GET /api/v1/doctors?q=...&locale=vi` (`s49`)
- **Auth:** `Authorization: Bearer <access_token>`
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "items": [
      {
        "doctor_id": "d0000000-0000-4000-8000-000000000001",
        "full_name": "BS. Cindy Hoa",
        "specialty": "Nội tổng quát",
        "bio": "Hỗ trợ trao đổi về các vấn đề sức khỏe thông thường và hướng dẫn chăm sóc phù hợp trong phạm vi chuyên môn.",
        "experience_years": 15,
        "languages": ["vi", "en"],
        "timezone": "Asia/Ho_Chi_Minh",
        "slot_duration_minutes": 30,
        "consultation_fee_minor": 240000,
        "currency": "VND",
        "status": "ACTIVE"
      }
    ]
  },
  "message": "SUCCESS"
}
```

### 10.2. `GET /api/v1/doctors/:doctorId?locale=vi` (`s50`) & `GET /api/v1/doctors/:doctorId/slots?date=YYYY-MM-DD` (`s51`)
- **Response `slots` (`200 OK`):**
```json
{
  "success": true,
  "data": {
    "doctor_id": "d0000000-0000-4000-8000-000000000001",
    "date": "2026-12-31",
    "timezone": "Asia/Ho_Chi_Minh",
    "slot_duration_minutes": 30,
    "slots": [
      { "local_time": "09:00", "slot_start_at": "2026-12-31T02:00:00Z", "slot_end_at": "2026-12-31T02:30:00Z", "available": true },
      { "local_time": "14:30", "slot_start_at": "2026-12-31T07:30:00Z", "slot_end_at": "2026-12-31T08:00:00Z", "available": false }
    ],
    "server_time": "2026-12-30T07:00:00Z"
  },
  "message": "SUCCESS"
}
```

### 10.3. `POST /api/v1/bookings/holds` (`s51` → `s52`)
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <unique-key>`
- **Request:**
```json
{
  "doctor_id": "d0000000-0000-4000-8000-000000000001",
  "patient_profile_id": "<profile-uuid>",
  "slot_start_at": "2026-12-31T02:00:00Z",
  "reason": "Trao đổi lịch chăm sóc sức khỏe hằng ngày",
  "confirm_patient": true
}
```
- **Response `201 Created`:** trả `operation_id` và `booking` (`status: "HELD"`, `payment_status: "UNPAID"`, `hold_expires_at`, `quote_amount_minor: 240000`, `cancel_cutoff_hours: 2`, `version: 1`).
  - Nếu `slot_start_at` không khớp `daily_slots` theo `timezone` bác sĩ hoặc lệch giây → **`422 VALIDATION_FAILED`**.
  - Nếu slot đã bị giữ/đặt → **`409 SLOT_UNAVAILABLE`**.

### 10.4. `POST /api/v1/bookings/:bookingId/checkout` (`s52` → `s53`)
- **Response `200 OK`:**
  - Khi `PAYMENT_GATEWAY=STRIPE`: `{ "action_type": "STRIPE_PAYMENT_SHEET", "reference_code": "PAY-...", "client_secret": "pi_..._secret_...", "amount_minor": 240000, "currency": "VND", "hold_expires_at": "..." }`.
  - Khi `PAYMENT_GATEWAY=SANDBOX`: `{ "action_type": "SANDBOX", "reference_code": "PAY-...", "amount_minor": 240000, "currency": "VND", "hold_expires_at": "..." }`.
  - **Lưu ý UX (Stripe PaymentSheet):** Sau khi PaymentSheet đóng trên app, FE gọi **bounded short polling** `GET /api/v1/bookings/:bookingId` mỗi **1.5–2 giây**, tối đa **6–8 lần (~15 giây)** rồi dừng và hiện nút *"Kiểm tra lại"* (không poll vô hạn).
  - Nếu hold đã hết hạn → **`409 HOLD_EXPIRED`**.

### 10.5. `POST /api/v1/bookings/:bookingId/sandbox/pay` *(chỉ bật khi `PAYMENT_GATEWAY=SANDBOX`)*
- **Request:** `{ "outcome": "CONFIRMED" }` hoặc `{ "outcome": "LATE_AFTER_EXPIRY" }`.
- **Response `200 OK`:**
  - `CONFIRMED`: `booking.status = "CONFIRMED"`, `payment_status = "VERIFIED"`, `needs_refund = false`.
  - `LATE_AFTER_EXPIRY`: `booking.status = "PAID_UNCONFIRMED"`, `payment_status = "VERIFIED"`, `needs_refund = true` (FE mở nút yêu cầu hoàn tiền sang `s58`).

### 10.6. `GET /api/v1/bookings` (`s55`) & `GET /api/v1/bookings/:bookingId` (`s56`, `s54`)
- Trả danh sách / chi tiết lịch kèm `status` và `payment_status` tách riêng, cộng `refund` nếu có.
- **Quyền xem:** Cả người đặt (`booker_account_id`) **và** chủ hồ sơ bệnh nhân (`profiles.owner_account_id`) đều xem được lịch khám đặt cho hồ sơ đó.

### 10.7. `GET /api/v1/bookings/:bookingId/change-preview` (`s57`)
- **Response `200 OK`:** trả `can_reschedule`, `can_cancel`, `eligible_for_full_refund`, `estimated_refund_minor`, `cancel_cutoff_hours`, `version`, `server_time`.

### 10.8. `POST /api/v1/bookings/:bookingId/reschedule` (`s52-change`)
- **Request:** `{ "new_slot_start_at": "2026-12-31T07:30:00Z", "expected_version": 2 }`
- **Response `200 OK`:** đổi lịch nguyên tử trong 1 transaction DB.
  - Nếu `new_slot_start_at` trùng slot hiện tại hoặc lệch `daily_slots` → **`422 VALIDATION_FAILED`**.
  - Nếu quá mốc cutoff (< 2 giờ trước giờ khám) → **`409 RESOURCE_STATE_CONFLICT`**.
  - Nếu slot mới đã đầy → **`409 SLOT_UNAVAILABLE`** và **lịch cũ giữ nguyên 100%**.

### 10.9. `POST /api/v1/bookings/:bookingId/cancel` (`s57` + `POP18`) & `POST /api/v1/bookings/:bookingId/refund/request` (`s54` → `s58`)
- **Request cancel:** `{ "reason": "Bận lịch đột xuất", "expected_version": 3 }`
- **Response cancel (`200 OK`):** `booking.status = "CANCELED"` (giải phóng slot ngay). Nếu hủy **trước mốc cutoff** và đã thanh toán → tạo `refund` (`reference_code: "REF-..."`):
  - Với `PAYMENT_GATEWAY=STRIPE`: gọi `POST /v1/refunds`, trả `refund.status = "PENDING"` / `"PROCESSING"` và cập nhật `"VERIFIED"` khi có webhook `charge.refunded` / `refund.updated`.
  - Với `PAYMENT_GATEWAY=SANDBOX`: `SandboxGateway.CreateRefund` tự hoàn tất và trả `refund.status = "VERIFIED"`.
  - Nếu hủy **sau mốc cutoff** (< 2 giờ) → `refund` không được tạo (`null` / omitted).
- Với ca `PAID_UNCONFIRMED`: gọi `POST /api/v1/bookings/:bookingId/refund/request` → **`202 Accepted`** (cùng cấu trúc `booking` + `refund`).

### 10.10. `GET /api/v1/bookings/:bookingId/refund?poll=true` (`s58`)
- Trả tiến độ hoàn tiền (`PENDING` → `PROCESSING` → `VERIFIED` / `FAILED`). Dùng khi FE polling sau hủy hoặc yêu cầu hoàn tiền.

### 10.11. `POST /api/v1/payments/webhooks/stripe` *(Server-to-Server)*
- Public endpoint, IP rate-limited, xác thực chữ ký `Stripe-Signature` HMAC-SHA256 kèm **cửa sổ chống replay 5 phút**.
- Xử lý idempotent:
  - `payment_intent.succeeded` → xác nhận `CHARGE` sang `VERIFIED`, chuyển booking sang `CONFIRMED` (còn hạn giữ chỗ) hoặc `PAID_UNCONFIRMED` (trễ hạn).
  - `charge.refunded` / `refund.updated` (`succeeded`) → đánh dấu `REFUND` sang `VERIFIED`.

### 10.12. Bảng mã lỗi Flow 14 & 15
| HTTP | `error.code` | Ý nghĩa & Hành động gợi ý cho FE |
| :--- | :--- | :--- |
| `401` | `AUTH_REQUIRED` | Chưa đăng nhập / JWT hết hạn. |
| `401` | `INVALID_SIGNATURE` | *(Webhook)* Sai chữ ký `Stripe-Signature` hoặc quá hạn 5 phút. |
| `403` | `ACCESS_DENIED` | Không có quyền xem/thao tác trên booking hoặc profile. |
| `404` | `RESOURCE_NOT_FOUND` | Không tìm thấy bác sĩ, booking hoặc giao dịch hoàn tiền. |
| `409` | `SLOT_UNAVAILABLE` | Khung giờ đã được giữ/đặt → tải lại `GET /doctors/:id/slots`. |
| `409` | `HOLD_EXPIRED` | Phiên giữ chỗ 5 phút đã hết hạn trước khi checkout → đặt lại slot. |
| `409` | `VERSION_CONFLICT` | `expected_version` cũ → refresh `GET /bookings/:id`. |
| `409` | `RESOURCE_STATE_CONFLICT` | Trạng thái booking không cho phép (vd đổi lịch sau cutoff). |
| `409` | `OPERATION_KEY_REUSED` | Tái sử dụng `Idempotency-Key` với payload khác. |
| `422` | `VALIDATION_FAILED` | Slot lệch lịch bác sĩ, đổi trùng slot cũ, thiếu `confirm_patient` hoặc sai định dạng field. |
| `503` | `GATEWAY_UNCONFIGURED` | Thiếu `STRIPE_SECRET_KEY` / `STRIPE_WEBHOOK_SECRET` khi bật `PAYMENT_GATEWAY=STRIPE`. |

---

## Phần 11: Flow 16 — Chuẩn bị Packet, Phòng Video 1–1 (`LiveKit`/`Sandbox`) & Tài liệu sau khám (`s59` → `s63`, `DOC03`, `DOC05`–`DOC07`)

> **Nguyên tắc bắt buộc (`HM-FLOW-16`):**
> - **Tách 5 lớp độc lập:** Quyền Packet ≠ Quyền Join phòng ≠ Trạng thái kết nối ≠ Xác nhận dịch vụ ≠ Tài liệu công bố.
> - **Phòng 1–1 chặt chẽ:** Chỉ **chủ hồ sơ bệnh nhân (`profiles.owner_account_id`)** và **bác sĩ được phân công (`doctors.account_id`, `status = ACTIVE`)** được qua Gate. Payer/caregiver đặt hộ bị chặn `403 ACCESS_DENIED`.
> - **Không bắt mua Family Plus** để chia sẻ dữ liệu gốc (`MEDICINE`, `HEALTH`, `REPORT`) trong buổi khám.
> - **Điều khiển kênh gọi qua `.env`:** `CONSULTATION_ROOM_PROVIDER=SANDBOX` (mặc định, 0 đồng) hoặc `LIVEKIT` (cần `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`). Hiện Render đã bật `LIVEKIT` (`wss://healmata-vqltatfd.livekit.cloud`).
> - **Tài khoản bác sĩ demo trên Render (mật khẩu chung `Doctor@12345`, đăng nhập qua `POST /api/v1/auth/sign-in/email`):**
>   - `doctor.cindy@healmata.dev` (`BS. Cindy Hoa` — `d0000000-0000-4000-8000-000000000001`)
>   - `doctor.laura@healmata.dev` (`BS. Laura Kim` — `d0000000-0000-4000-8000-000000000002`)
>   - `doctor.chris@healmata.dev` (`BS. Chris Tan` — `d0000000-0000-4000-8000-000000000003`)

### 11.1. `POST /api/v1/bookings/:bookingId/packet` (`s59` → `POP19` — Chia sẻ Packet)
- **Auth:** `Authorization: Bearer <patient_access_token>` *(chỉ chủ hồ sơ bệnh nhân; booking phải `CONFIRMED`)*
- **Request:**
```json
{
  "scopes": ["MEDICINE", "HEALTH", "REPORT"]
}
```
*(Giá trị hợp lệ: `"MEDICINE"`, `"HEALTH"`, `"REPORT"` — ít nhất 1 scope. Server tự chụp snapshot từ DB: tối đa 50 lịch thuốc `ACTIVE`, 7 ngày / 100 bản ghi sức khỏe, 3 báo cáo `READY`.)*
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
    "shared": true,
    "can_revoke": true,
    "packet": {
      "packet_id": "uuid",
      "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
      "shared_by_account_id": "patient-user-uuid",
      "version": 1,
      "scopes": ["MEDICINE", "HEALTH", "REPORT"],
      "snapshot_data": {
        "captured_at": "2026-12-31T02:50:00Z",
        "medications": [],
        "health_records": [],
        "reports": [],
        "missing_sources": ["MEDICINE", "HEALTH", "REPORT"]
      },
      "status": "ACTIVE",
      "expires_at": "2027-01-01T03:20:00Z",
      "created_at": "2026-12-31T02:50:00Z",
      "updated_at": "2026-12-31T02:50:00Z"
    }
  },
  "message": "SUCCESS"
}
```
*(Chia sẻ lại sẽ tự động thu hồi bản cũ và tăng `version` lên `2`.)*

### 11.2. `GET /api/v1/bookings/:bookingId/packet` (`s59`, `DOC05` — Xem Packet)
- **Auth:** Chủ hồ sơ bệnh nhân (`can_revoke: true`) **hoặc** bác sĩ được phân công (`can_revoke: false`).
- **Response `200 OK` (khi đang chia sẻ):** giống cấu trúc `11.1`.
- **Response `200 OK` (khi chưa chia sẻ / đã thu hồi / lịch bị hủy):**
```json
{
  "success": true,
  "data": {
    "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
    "shared": false,
    "can_revoke": false
  },
  "message": "SUCCESS"
}
```

### 11.3. `DELETE /api/v1/bookings/:bookingId/packet` (`POP19` — Thu hồi Packet)
- **Auth:** Chỉ chủ hồ sơ bệnh nhân.
- **Response `200 OK`:** *(Không trả ngược `snapshot_data` nặng về client sau khi đã thu hồi.)*
```json
{
  "success": true,
  "data": {
    "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
    "shared": false,
    "can_revoke": false
  },
  "message": "SUCCESS"
}
```

### 11.4. `POST /api/v1/bookings/:bookingId/session/join` (`s60`, `s61`, `DOC06` — Vào / Rejoin phòng 1–1)
- **Auth:** Chủ hồ sơ bệnh nhân (`role: "PATIENT"`) **hoặc** bác sĩ được phân công (`role: "DOCTOR"`).
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
    "room_name": "hm-room-aa6e2d21-77b3-425b-a536-544c750169b5-v2",
    "channel": "LIVEKIT",
    "ws_url": "wss://healmata-vqltatfd.livekit.cloud",
    "token": "<hs256-jwt-15m>",
    "expires_at": "2026-12-31T03:05:00Z",
    "role": "PATIENT",
    "session": {
      "session_id": "uuid",
      "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
      "channel": "LIVEKIT",
      "room_name": "hm-room-aa6e2d21-77b3-425b-a536-544c750169b5-v2",
      "status": "CONNECTED",
      "patient_joined_at": "2026-12-31T02:50:00Z",
      "doctor_joined_at": null,
      "version": 1,
      "created_at": "2026-12-31T02:50:00Z",
      "updated_at": "2026-12-31T02:50:00Z"
    }
  },
  "message": "SUCCESS"
}
```
*(FE dùng LiveKit SDK gọi `await room.connect(data.ws_url, data.token)`. Rejoin khi rớt mạng gọi lại đúng endpoint này — backend cấp JWT mới vào cùng `room_name`. Nếu phòng đã `ENDED` → **`409 SESSION_ENDED`**. Khi bật `LIVEKIT`, chỉ mở cửa từ `slot_start_at - 15 phút` đến `slot_end_at + 30 phút`, ngoài khung → **`409 RESOURCE_STATE_CONFLICT`**.)*

### 11.5. `GET /api/v1/bookings/:bookingId/session` (`s62` — Trạng thái 3 lớp độc lập)
- **Auth:** Chủ hồ sơ bệnh nhân hoặc bác sĩ được phân công.
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
    "booking_status": "CONFIRMED",
    "session_status": "ENDED",
    "service_confirmed": false,
    "document_status": "NOT_PUBLISHED",
    "published_document_version": 0,
    "has_active_packet": true,
    "session": {
      "session_id": "uuid",
      "status": "ENDED",
      "patient_joined_at": "2026-12-31T02:50:00Z",
      "doctor_joined_at": "2026-12-31T02:50:12Z",
      "ended_at": "2026-12-31T03:00:00Z",
      "ended_by_account_id": "doctor-user-uuid",
      "service_confirmed_at": null,
      "version": 3
    },
    "server_time": "2026-12-31T03:00:05Z"
  },
  "message": "SUCCESS"
}
```
*(`session_status`: `"WAITING"` | `"CONNECTED"` | `"ENDED"`. `document_status`: `"NOT_PUBLISHED"` | `"PUBLISHED"` | `"AMENDED"`.)*

### 11.6. `POST /api/v1/bookings/:bookingId/session/end` (`s61`, `DOC06` — Kết thúc phòng)
- **Auth:** Chủ hồ sơ bệnh nhân hoặc bác sĩ được phân công.
- **Response `200 OK`:** cùng cấu trúc `11.5` với `session_status: "ENDED"`. *(Không tự bật `service_confirmed = true`.)*

### 11.7. `POST /api/v1/bookings/:bookingId/service/confirm` (`DOC07` — Xác nhận dịch vụ tách biệt)
- **Auth:** Chỉ bác sĩ được phân công.
- **Response `200 OK`:** cùng cấu trúc `11.5` với `service_confirmed: true` và `session.service_confirmed_at` có timestamp.

### 11.8. `GET /api/v1/doctor/bookings?limit=20` (`DOC03` — Lịch khám được giao cho bác sĩ)
- **Auth:** Chỉ tài khoản có `doctors.account_id` và `status = ACTIVE` (bệnh nhân thường gọi → **`403 ACCESS_DENIED`**).
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "doctor_id": "d0000000-0000-4000-8000-000000000001",
    "items": [
      {
        "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
        "booking_code": "HM-F16-AA6E2",
        "doctor_id": "d0000000-0000-4000-8000-000000000001",
        "doctor_name": "BS. Cindy Hoa",
        "patient_profile_id": "profile-uuid",
        "timezone": "Asia/Ho_Chi_Minh",
        "slot_start_at": "2026-12-31T02:55:00Z",
        "slot_end_at": "2026-12-31T03:25:00Z",
        "status": "CONFIRMED",
        "payment_status": "VERIFIED",
        "version": 2
      }
    ]
  },
  "message": "SUCCESS"
}
```

### 11.9. `PUT /api/v1/bookings/:bookingId/document/draft` (`DOC07` — Lưu bản nháp tài liệu)
- **Auth:** Chỉ bác sĩ được phân công; booking phải `CONFIRMED` hoặc `COMPLETED`.
- **Request:**
```json
{
  "title": "Tóm tắt buổi tư vấn",
  "body": "Bản nháp chỉ bác sĩ xem được."
}
```
- **Response `200 OK`:** trả `DocumentResponse` với `status: "DRAFT"` và `draft: { document_id, status: "DRAFT", title, body, updated_at }`. *(Bệnh nhân không bao giờ thấy `draft`.)*

### 11.10. `POST /api/v1/bookings/:bookingId/document/publish` (`DOC07` → `POP20` — Công bố / Hiệu chỉnh Amendment)
- **Auth:** Chỉ bác sĩ được phân công; booking phải `CONFIRMED` hoặc `COMPLETED`.
- **Request (lần đầu `v1` — có thể bỏ trống `title`/`body` nếu đã có bản `DRAFT`):**
```json
{
  "title": "Tóm tắt buổi tư vấn",
  "body": "Uống đủ nước và tiếp tục theo dõi huyết áp hằng ngày."
}
```
- **Request (hiệu chỉnh `v2+` — bắt buộc `amendment_reason`, thiếu trả `422 VALIDATION_FAILED`):**
```json
{
  "title": "Tóm tắt buổi tư vấn (Bổ sung)",
  "body": "Uống đủ 2L nước mỗi ngày và ghi huyết áp sáng/tối.",
  "amendment_reason": "Bổ sung hướng dẫn ghi huyết áp"
}
```
- **Response `200 OK` (sau khi hiệu chỉnh `v2`):**
```json
{
  "success": true,
  "data": {
    "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
    "status": "AMENDED",
    "published": {
      "document_id": "uuid-v2",
      "booking_id": "aa6e2d21-77b3-425b-a536-544c750169b5",
      "status": "PUBLISHED",
      "version": 2,
      "title": "Tóm tắt buổi tư vấn (Bổ sung)",
      "body": "Uống đủ 2L nước mỗi ngày và ghi huyết áp sáng/tối.",
      "amendment_reason": "Bổ sung hướng dẫn ghi huyết áp",
      "published_at": "2026-12-31T03:05:00Z"
    },
    "amendments": [
      {
        "document_id": "uuid-v1",
        "status": "PUBLISHED",
        "version": 1,
        "title": "Tóm tắt buổi tư vấn",
        "body": "Uống đủ nước và tiếp tục theo dõi huyết áp hằng ngày.",
        "published_at": "2026-12-31T03:02:00Z"
      }
    ]
  },
  "message": "SUCCESS"
}
```

### 11.11. `GET /api/v1/bookings/:bookingId/document` (`s63`, `DOC07`) & `GET /api/v1/bookings/:bookingId/document/download` (`s63`)
- **`GET /document`:** trả cấu trúc như `11.10`:
  - `status`: `"NOT_PUBLISHED"` | `"DRAFT"` *(chỉ bác sĩ)* | `"PUBLISHED"` | `"AMENDED"`.
  - **Bệnh nhân** không bao giờ nhận trường `draft`.
- **`GET /document/download`:** trả file HTML sạch đã escape XSS (`Content-Type: text/html; charset=utf-8`, `Content-Disposition: attachment; filename="HealMata-<bookingCode>-v<version>.html"`). Nếu chưa có bản công bố → `404 RESOURCE_NOT_FOUND`.

### 11.12. Bảng mã lỗi Flow 16
| HTTP | `error.code` | Ý nghĩa & Hành động gợi ý cho FE |
| :--- | :--- | :--- |
| `401` | `AUTH_REQUIRED` | Chưa đăng nhập / JWT hết hạn. |
| `403` | `ACCESS_DENIED` | Payer/người ngoài không phải chủ hồ sơ, bệnh nhân gọi `/doctor/bookings`, hoặc bác sĩ không được phân công/bị tạm dừng. |
| `404` | `RESOURCE_NOT_FOUND` | Không tìm thấy booking, packet đang mở để thu hồi, hoặc tài liệu đã công bố để tải. |
| `409` | `SESSION_ENDED` | Phiên đã kết thúc, không thể rejoin phòng cũ. |
| `409` | `RESOURCE_STATE_CONFLICT` | Booking chưa `CONFIRMED`/`COMPLETED` (chia sẻ packet, join phòng, soạn/công bố tài liệu) hoặc ngoài khung giờ join (`LIVEKIT`). |
| `422` | `VALIDATION_FAILED` | Sai `scopes`, thiếu `title`/`body`, quá độ dài ký tự, hoặc sửa tài liệu đã công bố mà thiếu `amendment_reason`. |
| `503` | `ROOM_PROVIDER_NOT_CONFIGURED` | Bật `CONSULTATION_ROOM_PROVIDER=LIVEKIT` nhưng thiếu `LIVEKIT_URL`/`LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`. |

---

## Phần 12: Flow 17 — Phản ánh, Hỗ trợ & Kháng nghị (`s64`, `s65`, `s65-appeal`, `DOC09`, `OPS10`)

> **Nguyên tắc bắt buộc (`HM-FLOW-17`):**
> - **Tiếp nhận ≠ Kết luận; Quyết định ≠ Đã thực thi.** Quyết định `REFUND`/`AMEND`/`HOLD` chỉ ghi nhận quyết định, không tự hoàn tiền hay sửa tài liệu.
> - **Phân tách `visibility`:** Người gửi (`s65`) **chỉ** thấy sự kiện `PUBLIC`; nhân sự nội bộ (`OPS10`) thấy cả `PUBLIC` và `INTERNAL`.
> - **Chống xung đột lợi ích (COI):** Người duyệt không được trùng người gửi (`reporter_account_id`); khi duyệt đơn kháng nghị (`APPEALED`), người duyệt **bắt buộc khác** người ra quyết định ban đầu (`403 CONFLICT_OF_INTEREST`).
> - **RBAC theo miền (`users.system_role`):** `TECHNICAL → SUPPORT`, `PAYMENT → FINANCE`, `PRIVACY → PRIVACY`, `CLINICAL → CLINICAL`.

### 12.1. `POST /api/v1/support/cases` (`s64`, `DOC09` — Gửi phản ánh)
- **Headers:** `Authorization: Bearer <access_token>`, `Idempotency-Key: <unique-key>` *(khuyến nghị)*
- **Request:**
```json
{
  "category": "TECHNICAL",
  "reference_code": "HM-2810-042",
  "booking_id": "optional-booking-uuid",
  "description": "Phiên tư vấn bị gián đoạn giữa chừng.",
  "attachment_name": "screenshot.png",
  "confirm_submit": true
}
```
- **Response `201 Created`:**
```json
{
  "success": true,
  "data": {
    "operation_id": "pm-case-123",
    "case": {
      "case_id": "74e564f9-e1e5-4a4b-a4dc-2765e9b1dd30",
      "case_code": "CASE-A1B2C3D4",
      "reporter_account_id": "40a337a2-da7b-4e9e-a827-1b321093de15",
      "reporter_role": "OWNER",
      "category": "TECHNICAL",
      "reference_code": "HM-2810-042",
      "booking_id": "optional-booking-uuid",
      "description": "Phiên tư vấn bị gián đoạn giữa chừng.",
      "attachment_name": "screenshot.png",
      "status": "RECEIVED",
      "decision_action": "NONE",
      "version": 1,
      "created_at": "2026-12-31T08:52:40Z",
      "updated_at": "2026-12-31T08:52:40Z"
    },
    "events": [
      {
        "event_id": "ev-uuid-1",
        "case_id": "74e564f9-e1e5-4a4b-a4dc-2765e9b1dd30",
        "actor_account_id": "40a337a2-da7b-4e9e-a827-1b321093de15",
        "event_type": "SUBMITTED",
        "visibility": "PUBLIC",
        "content": "Phiên tư vấn bị gián đoạn giữa chừng.",
        "created_at": "2026-12-31T08:52:40Z"
      }
    ]
  },
  "message": "SUCCESS"
}
```

### 12.2. `GET /api/v1/support/cases?q=&limit=20` & `GET /api/v1/support/cases/:caseId` (`s65`)
- **Danh sách `GET /api/v1/support/cases?q=&limit=20` → `200 OK`:**
```json
{
  "success": true,
  "data": {
    "items": [
      {
        "case_id": "74e564f9-e1e5-4a4b-a4dc-2765e9b1dd30",
        "case_code": "CASE-A1B2C3D4",
        "reporter_role": "OWNER",
        "category": "TECHNICAL",
        "reference_code": "HM-2810-042",
        "description": "Phiên tư vấn bị gián đoạn giữa chừng.",
        "status": "IN_REVIEW",
        "decision_action": "NONE",
        "version": 3,
        "created_at": "2026-12-31T08:52:40Z",
        "updated_at": "2026-12-31T08:53:00Z"
      }
    ]
  },
  "message": "SUCCESS"
}
```
- **Chi tiết `GET /api/v1/support/cases/:caseId` → `200 OK`:** trả `{ "case": {...}, "events": [...] }` (**chỉ gồm event có `visibility = "PUBLIC"`**).

### 12.3. `POST /api/v1/support/cases/:caseId/supplements` (`s65` — Bổ sung thông tin)
- **Request:** `{ "content": "Bổ sung thời điểm rớt mạng lúc 09:12." }`
- **Response `200 OK`:** trả `{ "case": { ..., "version": 2 }, "events": [ ..., { "event_type": "SUPPLEMENT", "visibility": "PUBLIC", "content": "Bổ sung thời điểm rớt mạng lúc 09:12." } ] }` (append-only, không xóa/sửa lời gửi cũ).

### 12.4. `POST /api/v1/support/cases/:caseId/appeal` (`s65-appeal` — Kháng nghị quyết định)
- **Headers:** `Idempotency-Key: <unique-key>` *(khuyến nghị)*
- **Request:** `{ "reason": "Đề nghị xem xét lại bằng chứng.", "expected_decision_version": 4 }`
- **Response `200 OK`:** chỉ cho phép khi `status == "DECIDED"` và đúng `expected_decision_version`. Trả `{ "operation_id": "...", "case": { ..., "status": "APPEALED", "version": 5 }, "events": [ ..., { "event_type": "APPEALED", "visibility": "PUBLIC", "decision_version": 4, "content": "Đề nghị xem xét lại bằng chứng." } ] }`.

### 12.5. Ops Queue (`OPS10` — yêu cầu `system_role` ∈ `{SUPPORT, FINANCE, PRIVACY, CLINICAL}`)
- **`GET /api/v1/ops/support/cases?team=&status=&q=&limit=20` → `200 OK`:** `{ "items": [ SupportCase, ... ] }`.
- **`GET /api/v1/ops/support/cases/:caseId` → `200 OK`:** `{ "case": {...}, "events": [...] }` *(kèm cả sự kiện `INTERNAL`)*.
- **`POST /api/v1/ops/support/cases/:caseId/route`** *(chỉ `SUPPORT`)*:
  - **Request:** `{ "team": "PAYMENT", "note": "Chuyển Finance đối soát", "expected_version": 2 }`
  - **Response `200 OK`:** `{ "case": { ..., "assigned_team": "PAYMENT", "assigned_staff_id": "...", "status": "IN_REVIEW", "version": 3 }, "events": [ ..., { "event_type": "ROUTED", "visibility": "INTERNAL", "content": "Routed to PAYMENT: Chuyển Finance đối soát" } ] }`.
- **`POST /api/v1/ops/support/cases/:caseId/decide`** *(đúng vai theo miền)*:
  - **Request:** `{ "decision_text": "Xác nhận tạm giữ khoản chi.", "action": "EXPLAIN|REFUND|AMEND|HOLD", "expected_version": 3 }`
  - **Response `200 OK`:** `{ "case": { ..., "status": "DECIDED", "decision_text": "Xác nhận tạm giữ khoản chi.", "decision_action": "HOLD", "decided_by_account_id": "...", "decided_at": "...", "version": 4 }, "events": [ ..., { "event_type": "DECIDED", "visibility": "PUBLIC", "decision_version": 4, "content": "Xác nhận tạm giữ khoản chi." } ] }`.

### 12.6. Bảng mã lỗi Flow 17
| HTTP | `error.code` | Ý nghĩa |
| :--- | :--- | :--- |
| `401` | `AUTH_REQUIRED` | Chưa đăng nhập / JWT hết hạn. |
| `403` | `ACCESS_DENIED` | Sai chủ ca phản ánh hoặc sai `system_role` theo miền. |
| `403` | `CONFLICT_OF_INTEREST` | Người duyệt trùng người gửi hoặc trùng người ra quyết định ban đầu khi duyệt kháng nghị. |
| `404` | `RESOURCE_NOT_FOUND` | Không tìm thấy ca phản ánh. |
| `409` | `VERSION_CONFLICT` | `expected_version` / `expected_decision_version` đã cũ. |
| `409` | `RESOURCE_STATE_CONFLICT` | Trạng thái ca không cho phép (vd kháng nghị khi chưa `DECIDED`). |
| `409` | `OPERATION_KEY_REUSED` | Tái sử dụng `Idempotency-Key` với payload khác. |
| `422` | `VALIDATION_FAILED` | Thiếu `confirm_submit`, sai `category`/`action`/`team`, hoặc vượt giới hạn ký tự. |

---

## Phần 13: Flow 18 — Đối soát & Chi trả Bác sĩ (`OPS11`, `OPS12-*`, `DOC08`) & Flow 09 — Tra cứu Operation Sync

> **Nguyên tắc bắt buộc (`HM-FLOW-18` & `HM-FLOW-09`):**
> - **Tách nhiệm vụ 3 vai (`users.system_role`):**
>   - `FINANCE`: đối soát sổ cái (`ensure`/`match`/`adjustments`), xác minh tài khoản nhận chi (`payee-account`), đặt/gỡ tạm giữ (`hold`), lập đề xuất chi (`propose`).
>   - `FINANCE_REVIEWER`: duyệt (`APPROVED` / `RETURNED` / `REJECTED`) — **bắt buộc khác** `prepared_by_account_id` (`403 SEPARATION_OF_DUTIES_VIOLATION`).
>   - `FINANCE_EXECUTOR`: thực thi chi trả (`execute`, idempotent nếu đã `PAID`).
> - **3NF không trùng lặp số tiền:** `consultation_payables` tính động `gross_minor`, `platform_fee_minor`, `adjustment_minor`, `net_payable_minor`, `currency` bằng `JOIN consultation_bookings`; chỉ chốt `payout_snapshot` bất biến khi lập đề xuất chi.
> - **Chống chi sai:** Mọi cập nhật tài khoản nhận chi (`payee-account`), thêm điều chỉnh (`adjustments`), hoặc bật tạm giữ (`hold`) trên khoản chưa `PAID` sẽ tự động vô hiệu hóa đề xuất đang `PENDING`/`APPROVED` (`proposal_status = "NONE"`, tăng `version`).
> - **Liên kết Flow 17 → Flow 18:** Quyết định `HOLD` trong Flow 17 gọi trực tiếp `PlaceHoldForBooking` (DIP hook) để khóa chi trả booking tương ứng.

### 13.1. `POST /api/v1/ops/payouts/payables/ensure` (`OPS11` — `FINANCE`)
- **Request:** `{ "booking_id": "<uuid>" }`
- **Response `200 OK`** (idempotent theo `booking_id`):
```json
{
  "success": true,
  "data": {
    "payable_id": "ee11ca35-1eff-465c-9fd1-94c029a537af",
    "payable_code": "PAYABLE-9F3C2A1B",
    "booking_id": "b1111111-1111-4111-8111-111111111111",
    "booking_code": "HM-PM-123456",
    "doctor_id": "d0000000-0000-4000-8000-000000000001",
    "doctor_name": "BS. Cindy Hoa",
    "booking_status": "COMPLETED",
    "gross_minor": 500000,
    "platform_fee_minor": 50000,
    "adjustment_minor": 0,
    "net_payable_minor": 450000,
    "currency": "VND",
    "charge_verified": true,
    "service_confirmed_at": "2026-12-31T08:30:00Z",
    "is_on_hold": false,
    "proposal_status": "NONE",
    "proposal_version": 0,
    "payout_status": "NONE",
    "version": 1,
    "created_at": "2026-12-31T08:52:45Z",
    "updated_at": "2026-12-31T08:52:45Z"
  },
  "message": "SUCCESS"
}
```

### 13.2. `GET /api/v1/ops/payouts/payables?payout_status=&proposal_status=&limit=20` & `GET /api/v1/ops/payouts/payables/:payableId`
- **Role:** `FINANCE`, `FINANCE_REVIEWER`, `FINANCE_EXECUTOR`.
- **List `200 OK`:** `{ "items": [ Payable, ... ] }`.
- **Detail `200 OK`:**
```json
{
  "success": true,
  "data": {
    "payable": {
      "payable_id": "ee11ca35-1eff-465c-9fd1-94c029a537af",
      "payable_code": "PAYABLE-9F3C2A1B",
      "gross_minor": 500000,
      "platform_fee_minor": 50000,
      "adjustment_minor": -10000,
      "net_payable_minor": 440000,
      "currency": "VND",
      "proposal_status": "APPROVED",
      "payout_status": "PAID",
      "payout_reference": "PAYOUT-7C8D9E0F",
      "payout_snapshot": {
        "doctor_id": "d0000000-0000-4000-8000-000000000001",
        "account_holder_name": "DR CINDY HOA",
        "bank_name": "VCB",
        "account_last4": "4321",
        "payee_version": 1,
        "gross_minor": 500000,
        "platform_fee_minor": 50000,
        "adjustment_minor": -10000,
        "net_payable_minor": 440000,
        "currency": "VND",
        "proposal_version": 2
      }
    },
    "payee_account": {
      "doctor_id": "d0000000-0000-4000-8000-000000000001",
      "account_holder_name": "DR CINDY HOA",
      "bank_name": "VCB",
      "account_last4": "4321",
      "evidence_ref": "kyc-001",
      "verified_by_account_id": "...",
      "verified_at": "2026-12-31T08:52:50Z",
      "version": 1,
      "updated_at": "2026-12-31T08:52:50Z"
    },
    "adjustments": [
      {
        "adjustment_id": "adj-uuid-1",
        "adjustment_code": "AUD-1A2B3C4D",
        "payable_id": "ee11ca35-1eff-465c-9fd1-94c029a537af",
        "evidence_ref": "ev-001",
        "amount_minor": -10000,
        "reason": "Điều chỉnh phí giao dịch",
        "created_by_account_id": "...",
        "created_at": "2026-12-31T08:52:48Z"
      }
    ]
  },
  "message": "SUCCESS"
}
```

### 13.3. `POST /api/v1/ops/payouts/payables/:payableId/match` (`OPS11` — `FINANCE`)
- Yêu cầu booking đã có `booking_transactions` (`kind = 'CHARGE'`, `status = 'VERIFIED'`).
- **Response `200 OK`:** trả `Payable` với `ledger_matched_at` và `matched_by_account_id`.

### 13.4. `POST /api/v1/ops/payouts/payables/:payableId/adjustments` (`OPS11` — `FINANCE`)
- **Request:** `{ "amount_minor": -10000, "reason": "Điều chỉnh phí giao dịch", "evidence_ref": "ev-001" }`
- **Response `201 Created`:** trả `PayableDetailResponse` (`payable` đã tính lại `adjustment_minor`/`net_payable_minor`, `payee_account`, `adjustments[]`). Tự reset đề xuất cũ nếu chưa `PAID`.

### 13.5. `POST /api/v1/ops/payouts/payables/:payableId/hold` (`OPS12-proposal` — `FINANCE`)
- **Request:** `{ "is_on_hold": true, "reason": "Chờ xử lý khiếu nại" }` *(bắt buộc `reason` khi `is_on_hold = true`)*.
- **Response `200 OK`:** trả `Payable` với `is_on_hold`, `hold_reason` mới (`409 INVALID_STATE` nếu đã `PAID`).

### 13.6. `PUT /api/v1/ops/payouts/doctors/:doctorId/payee-account` (`OPS12-payee` — `FINANCE`)
- **Request:** `{ "account_holder_name": "DR CINDY HOA", "bank_name": "VCB", "account_last4": "4321", "evidence_ref": "kyc-001" }`
- **Response `200 OK`:** trả `DoctorPayoutAccount` (`doctor_id`, `account_holder_name`, `bank_name`, `account_last4`, `evidence_ref`, `verified_by_account_id`, `verified_at`, `version`, `updated_at`).
- `account_last4` bắt buộc đúng 4 chữ số. Cập nhật tài khoản tự hủy đề xuất `PENDING`/`APPROVED` của bác sĩ đó trên các khoản chưa `PAID`.

### 13.7. `POST /api/v1/ops/payouts/payables/:payableId/propose` (`OPS12-proposal` — `FINANCE`)
- Yêu cầu: không `is_on_hold`, đã `ledger_matched_at`, đã `service_confirmed_at`, đã xác minh `payee_account`, và `net_payable_minor > 0`.
- **Response `200 OK`:** trả `Payable` với `proposal_status = "PENDING"`, `proposal_version` tăng 1, `prepared_by_account_id` và `payout_snapshot` đã khóa.

### 13.8. `POST /api/v1/ops/payouts/payables/:payableId/review` (`OPS12-approval` — `FINANCE_REVIEWER`)
- **Request:** `{ "decision": "APPROVED|RETURNED|REJECTED", "reason": "Bắt buộc khi RETURNED/REJECTED" }`
- **Response `200 OK`:** trả `Payable` với `proposal_status`, `reviewed_by_account_id`, `reviewed_at`, `review_reason`.
- Nếu `reviewer_id == prepared_by_account_id` → `403 SEPARATION_OF_DUTIES_VIOLATION`.

### 13.9. `POST /api/v1/ops/payouts/payables/:payableId/execute` (`OPS12-payout` — `FINANCE_EXECUTOR`)
- Chỉ cho phép khi `proposal_status == "APPROVED"` và không bị `is_on_hold`.
- **Response `200 OK`:** trả `Payable` với `payout_status = "PAID"`, `payout_reference`, `executed_by_account_id`, `paid_at` (idempotent nếu đã `PAID`).

### 13.10. `GET /api/v1/ops/payouts/payables/:payableId/check` (`FINANCE` | `FINANCE_REVIEWER` | `FINANCE_EXECUTOR`)
- **Response `200 OK`:** trả `Payable` mới nhất để đối soát.

### 13.11. `GET /api/v1/doctor/statements?limit=20` (`DOC08` — `DOCTOR`)
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "doctor_id": "d0000000-0000-4000-8000-000000000001",
    "items": []
  },
  "message": "SUCCESS"
}
```
  Mỗi phần tử trong `items` là đối tượng `Payable` của chính bác sĩ đang đăng nhập (`gross_minor`, `platform_fee_minor`, `adjustment_minor`, `net_payable_minor`, `proposal_status`, `payout_status`, `paid_at`).

### 13.12. `GET /api/v1/operations/:operationId` (`Flow 09` — mọi user đã đăng nhập)
- Phục vụ bởi route dùng chung sẵn có (`internal/medication/routes.go`), tra cứu bảng `operations` cô lập chặt theo `actor_account_id = user đang đăng nhập`.
- **Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "operation_id": "op-pm-1798707074",
    "resource_scope": "SUPPORT",
    "command_type": "SUBMIT_SUPPORT_CASE",
    "status": "SUCCEEDED",
    "response_payload": { "case_code": "CASE-PM" },
    "created_at": "2026-12-31T08:51:14Z"
  },
  "message": "OPERATION_FOUND"
}
```

### 13.13. Bảng mã lỗi Flow 18 & Flow 09
| HTTP | `error.code` | Ý nghĩa |
| :--- | :--- | :--- |
| `422` | `VALIDATION_FAILED` | Thiếu trường bắt buộc, sai định dạng UUID, `account_last4` sai định dạng, `amount_minor = 0`, hoặc thiếu `reason`. |
| `403` | `FORBIDDEN` | Sai `system_role` (hoặc tài khoản không liên kết hồ sơ bác sĩ). |
| `403` | `SEPARATION_OF_DUTIES_VIOLATION` | `FINANCE_REVIEWER` trùng với người lập đề xuất chi (`prepared_by_account_id`). |
| `404` | `NOT_FOUND` | Không tìm thấy payable, doctor, booking hoặc operation receipt của actor hiện tại. |
| `409` | `PAYABLE_ON_HOLD` | Khoản chi đang tạm giữ (`is_on_hold = true`), chặn lập đề xuất / duyệt / chi trả. |
| `409` | `PAYEE_NOT_VERIFIED` | Chưa xác minh tài khoản nhận chi của bác sĩ. |
| `409` | `INVALID_STATE` | Sai trạng thái (chưa đối soát, chưa xác nhận dịch vụ, đã `PAID`, hoặc đề xuất chưa `APPROVED`). |
