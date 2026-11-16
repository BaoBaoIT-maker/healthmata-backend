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

Trong thư mục [`/postman`](./postman) của mã nguồn backend đã có sẵn **6 bộ Postman Collections** chuẩn chỉnh, tích hợp sẵn script tự động lưu Token và sinh `Idempotency-Key`:

| Tên File Collection | Mô tả nội dung kiểm thử |
| :--- | :--- |
| `HealMata_Auth_Contract.postman_collection.json` | Toàn bộ Flow 01: Đăng nhập Email, Social, Session Restore, Account Linking, Rate Limit, Đăng xuất (Logout) |
| `HealMata_Flow_02_Create_Medication_Schedule.postman_collection.json` | Flow 02: Tạo lịch uống thuốc mới (Daily, Weekdays, One-Time, Fallback Timezone) |
| `HealMata_Flow_02_Get_Medication_Schedule.postman_collection.json` | Flow 02: Lấy chi tiết lịch (Active, Stopped, Chặn rò rỉ dữ liệu chéo profile) |
| `HealMata_Flow_02_List_Medication_Schedules.postman_collection.json` | Flow 02: Lấy danh sách lịch thuốc có phân trang (`page`, `limit`) & lọc theo `status` |
| `HealMata_Flow_02_Update_Medication_Schedule.postman_collection.json` | Flow 02: Cập nhật thông tin lịch thuốc (Kiểm soát xung đột OCC & Idempotency) |
| `HealMata_Flow_02_Stop_Medication_Schedule.postman_collection.json` | Flow 02: Dừng lịch uống thuốc trong app (Popup HM-POP-04, bảo tồn lịch sử) |

> [!TIP] **Cấu hình Biến Môi Trường (Collection Variables) trong Postman:**  
> - **`baseUrl`**: `https://healthmata-api.onrender.com` *(Lưu ý: **KHÔNG** điền đuôi `/api/v1` vào biến này, vì các request trong collection đã được ghép sẵn biến `{{apiPrefix}}`)*.  
> - **`apiPrefix`**: `/api/v1`  
> - Sau khi cấu hình, chỉ cần chạy request `00. Auth - Sign In Email` là token sẽ tự động được lưu để chạy toàn bộ các test case tiếp theo.

---

## 3. Tài khoản Test có sẵn trên Render Database

Hệ thống đã nạp sẵn các tài khoản mẫu trong cơ sở dữ liệu để Frontend test ngay:

| Email | Mật khẩu | Trạng thái | Mục đích test |
| :--- | :--- | :---: | :--- |
| `test@example.com` | `CorrectPassword123!` | `active` | Tài khoản chính test đăng nhập email, session restore, xung đột link |
| `other_user@example.com` | `CorrectPassword123!` | `active` | Tài khoản thứ 2 test chống chiếm đoạt chéo (`PROVIDER_ALREADY_LINKED`) |
| `disabled@example.com` | `CorrectPassword123!` | `disabled` | Test kịch bản tài khoản bị khóa (`403 ACCOUNT_DISABLED`) |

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

## 5. Chi tiết các API Endpoints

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

### 4.7. Đăng xuất & Thu hồi Phiên (Logout / Revoke Session)
- **Method:** `DELETE`
- **Route:** `https://healthmata-api.onrender.com/api/v1/auth/session`
- **Auth Required:** `Yes` (Bearer Access Token)
- **Headers:**
  - `Authorization: Bearer <access_token>`
  - `Content-Type: application/json`
- **Request Body:**
  ```json
  {
    "refresh_token": "9f83c18b76e27419842c26f04754a631bc25252873fe736b",
    "all_devices": false
  }
  ```
  *(Truyền `all_devices: true` nếu người dùng chọn "Đăng xuất khỏi tất cả các thiết bị")*.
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
  1. Gửi request `DELETE /api/v1/auth/session`.
  2. Dù server trả về thành công hay mất kết nối mạng (offline), Frontend **bắt buộc dọn sạch**:
     - Xóa `access_token` và `refresh_token` trong iOS Keychain / Android EncryptedSharedPreferences.
     - Xóa cache dữ liệu bệnh nhân cục bộ trên thiết bị (SQLite / Realm).
     - Reset toàn bộ Global State (Redux / Zustand).
     - Điều hướng người dùng về màn hình Đăng nhập (`s02`).

---

## 6. Bảng Tổng hợp Mã Lỗi Chuẩn Hóa (Error Codes Reference)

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
