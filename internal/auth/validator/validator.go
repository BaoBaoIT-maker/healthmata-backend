package validator

// RequestValidator defines the contract for validating auth request payloads.
type RequestValidator interface {
	Validate(payload any) error
}
