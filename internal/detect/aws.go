package detect

type awsDetector struct{}

func (awsDetector) Name() string {
	return "aws_access_key"
}

func (awsDetector) Match(line string, _ Context) []Finding {
	return regexFindings("aws_access_key", `AKIA[A-Z0-9]{16}`, "https://sts.amazonaws.com/", line)
}

func init() {
	Register(awsDetector{})
}
