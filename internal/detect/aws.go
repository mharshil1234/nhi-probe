package detect

import "regexp"

var awsPattern = regexp.MustCompile(`AKIA[A-Z0-9]{16}\b`)

type awsDetector struct{}

func (awsDetector) Name() string {
	return "aws_access_key"
}

func (awsDetector) Match(line string, _ Context) []Finding {
	return regexFindings("aws_access_key", awsPattern, "https://sts.amazonaws.com/", line)
}

func init() {
	Register(awsDetector{})
}
