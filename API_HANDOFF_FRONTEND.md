# HealMata — Authentication API Documentation (For Frontend / React Native)

> **Tài liệu Hướng dẫn Tích hợp & Kiểm thử API Xác thực (HM-SCR-02)**  
> **Backend Environment:** Live Render Production  
> **Base URL:** `https://healthmata-api.onrender.com/api/v1`  
> **Author:** Backend Team  
> **Target:** Mobile App (iOS / Android React Native) & Web Frontend  

---

## 1. Thông tin Chung & Môi trường

| Mục | Thông tin |
| :--- | :--- |
| **Live Base URL** | `https://healthmata-api.onrender.com/api/v1` |
| **Content-Type** | `application/json` (cho toàn bộ request có body) |
| **Authentication Header** | `Authorization: Bearer <access_token>` (dành cho API yêu cầu xác thực) |
| **Tracking Header (Khuyên dùng)** | `X-Correlation-ID: <UUID>` (Client tự sinh hoặc nhận từ response của server để truy vết lỗi) |
| **Chính sách lưu Token** | Mobile **bắt buộc** lưu `access_token` và `refresh_token` trong **Secure Storage** (iOS Keychain / Android EncryptedSharedPreferences). Tuyệt đối không lưu plaintext trong `AsyncStorage`. |

---

## 2. Tài khoản Test có sẵn trên Render Database

Hệ thống đã nạp sẵn các tài khoản mẫu trong cơ sở dữ liệu để Frontend test ngay:

| Email | Mật khẩu | Trạng thái | Mục đích test |
| :--- | :--- | :---: | :--- |
| `test@example.com` | `CorrectPassword123!` | `active` | Tài khoản chính test đăng nhập email, session restore, xung đột link |
| `other_user@example.com` | `CorrectPassword123!` | `active` | Tài khoản thứ 2 test chống chiếm đoạt chéo (`PROVIDER_ALREADY_LINKED`) |
| `disabled@example.com` | `CorrectPassword123!` | `disabled` | Test kịch bản tài khoản bị khóa (`403 ACCOUNT_DISABLED`) |

---

## 3. Khung Định dạng Response Chuẩn (Envelope Format)

### 3.1. Phản hồi Thành công (Success Envelope)
```json
{
  "success": true,
  "data": { ... },
  "message": "MESSAGE_CODE"
}
```

### 3.2. Phản hồi Thất bại (Error Envelope)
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

## 4. Chi tiết các API Endpoints

### 4.1. Health Check (Kiểm tra trạng thái Server)
- **Method:** `GET`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/health`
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

### 4.2. Đăng nhập bằng Email & Mật khẩu
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/sign-in/email`
- **Auth Required:** `No`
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
  - Nếu `first_setup_completed == false` $\rightarrow$ Điều hướng sang màn hình **Onboarding / Nhập thông tin ban đầu**.
  - Nếu `first_setup_completed == true` $\rightarrow$ Điều hướng thẳng vào màn hình **Home Dashboard**.
- **Mã lỗi thường gặp:**
  - `401 INVALID_CREDENTIALS`: Sai email hoặc mật khẩu (Chống dò quét thông tin: thông báo chung, không tiết lộ email có tồn tại hay không).
  - `403 ACCOUNT_DISABLED`: Tài khoản đã bị quản trị viên vô hiệu hóa.
  - `429 RATE_LIMITED`: Thử sai quá 5 lần/phút (Header có `Retry-After`).

---

### 4.3. Đăng nhập qua Mạng Xã hội (Google / Facebook)
Mobile lấy ID Token từ Google SDK hoặc Access Token từ Facebook SDK rồi gửi lên Backend xác thực server-side.

- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/sign-in/social`
- **Auth Required:** `No`
- **Request Body:**
  ```json
  {
    "provider": "google",
    "identity_token": "eyJhbGciOiJSUzI1NiIsImtpZCI6...",
    "platform": "ios"
  }
  ```
  *(Hỗ trợ `provider`: `"google"` hoặc `"facebook"`)*.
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
- **Response `409 Conflict` (Chính sách Không Tự Động Gộp - Bắt buộc liên kết):**
  Xảy ra khi email Google trả về đã tồn tại trên một tài khoản mật khẩu có sẵn nhưng **chưa được liên kết**:
  ```json
  {
    "success": false,
    "error": {
      "code": "ACCOUNT_LINK_REQUIRED",
      "message": "This email is already used for a HealMata account. Log in to that account to continue linking."
    }
  }
  ```
  👉 **Hành vi xử lý của Frontend:** Điều hướng người dùng sang màn hình yêu cầu đăng nhập tài khoản mật khẩu gốc, sau đó gọi tiếp API `POST /auth/providers/link` để hoàn tất liên kết.

---

### 4.4. Liên kết Tài khoản Mạng Xã Hội (Account Linking)
Thực hiện sau khi người dùng đã đăng nhập vào tài khoản HealMata và muốn liên kết thêm Google/Facebook.

- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/providers/link`
- **Auth Required:** **`Yes` (`Authorization: Bearer <access_token>`)**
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
- **Mã lỗi nghiệp vụ (409 Conflict):**
  - `409 PROVIDER_ALREADY_LINKED`: Tài khoản Google này đã bị người khác liên kết trên hệ thống.
  - `409 EMAIL_CONFLICT`: Email của Google không khớp với email tài khoản HealMata đang đăng nhập.

---

### 4.5. Làm mới Phiên Đăng Nhập (Restore Session / Token Rotation)
Gọi khi Access Token hết hạn (khi app nhận lỗi `401` từ các API nghiệp vụ) hoặc khi mở app:

- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/session/restore`
- **Auth Required:** `No` (Gửi `refresh_token` trong Body)
- **Request Body:**
  ```json
  {
    "refresh_token": "9f83c18b76e27419842c26f04754a631bc25252873fe736b...",
    "device_id": "optional-device-uuid"
  }
  ```
- **Response `200 OK`:**
  Trả về cặp token xoay vòng mới (Refresh Token Rotation):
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
- **Lưu ý bảo mật (Token Reuse Detection):**
  - Nếu `refresh_token` đã hết hạn $\rightarrow$ Trả về `401 SESSION_EXPIRED`.
  - Nếu một `refresh_token` cũ đã bị xoay vòng mà bị gửi lại lần nữa $\rightarrow$ Hệ thống kích hoạt chế độ chống đánh cắp token, thu hồi toàn bộ session của tài khoản và trả về `401 SESSION_REVOKED` $\rightarrow$ Frontend bắt buộc phải xóa Keychain/Storage và đẩy người dùng về màn hình Login.

---

### 4.6. Khôi phục Mật khẩu (Account Recovery)
- **Method:** `POST`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/recovery`
- **Auth Required:** `No`
- **Request Body:**
  ```json
  {
    "email": "patient@example.com"
  }
  ```
- **Response `200 OK` (Anti-User Enumeration):**
  Luôn trả về phản hồi thành công giống nhau dù email có tồn tại hay không nhằm ngăn chặn kẻ xấu dò quét danh sách email:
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

---

## 5. Bảng Tổng hợp Mã Lỗi Chuẩn Hóa (Error Codes Reference)

| Error Code | HTTP Status | Ý nghĩa & Hướng dẫn xử lý cho Frontend |
| :--- | :---: | :--- |
| `AUTH_BAD_REQUEST` | 400 | Sai cú pháp JSON gửi lên. |
| `AUTH_VALIDATION_ERROR` | 400 | Thiếu trường bắt buộc, email sai định dạng, provider không hỗ trợ. |
| `AUTH_UNAUTHORIZED` | 401 | Thiếu hoặc sai header `Authorization: Bearer <token>`. |
| `INVALID_CREDENTIALS` | 401 | Sai email hoặc mật khẩu. Hiển thị: *"Unable to log in. Check your details or try again."* |
| `INVALID_PROVIDER_TOKEN` | 401 | Token Google/Facebook hết hạn hoặc không hợp lệ. |
| `SESSION_EXPIRED` | 401 | Refresh token đã hết hạn. Yêu cầu đăng nhập lại. |
| `SESSION_REVOKED` | 401 | Phiên đăng nhập bị thu hồi (đăng xuất hoặc phát hiện lộ token). |
| `ACCOUNT_DISABLED` | 403 | Tài khoản bị khóa. Hiển thị thông báo liên hệ hỗ trợ. |
| `ACCOUNT_LINK_REQUIRED` | 409 | Email Google trùng tài khoản mật khẩu có sẵn. Điều hướng sang màn hình liên kết. |
| `PROVIDER_ALREADY_LINKED` | 409 | Tài khoản mạng xã hội này đã được liên kết với người dùng khác. |
| `EMAIL_CONFLICT` | 409 | Email của mạng xã hội không khớp với email tài khoản đang đăng nhập. |
| `EMAIL_MISSING` | 422 | Người dùng từ chối cấp quyền email khi bấm Google/Facebook Sign-In. |
| `RATE_LIMITED` | 429 | Gửi quá 5 request/phút. Hiển thị đếm ngược theo header `Retry-After`. |
| `AUTH_INTERNAL_ERROR` | 500 | Lỗi server nội bộ. Hiển thị: *"An unexpected error occurred. Please try again."* |
