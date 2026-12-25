package fakeprovider

type HeadReplacement int

const (
	HeadKept HeadReplacement = iota
	HeadReplacedBeforeMergeCheck
	HeadReplacedBeforeMergeRequest
	HeadReplacedDuringMerge
)

func (r HeadReplacement) reported() string {
	if r == HeadReplacedBeforeMergeCheck {
		return fakeForeignSHA
	}

	return PushedSHA
}

func (r HeadReplacement) current() string {
	if r == HeadKept || r == HeadReplacedDuringMerge {
		return PushedSHA
	}

	return fakeForeignSHA
}

func (r HeadReplacement) merged() string {
	if r == HeadKept {
		return PushedSHA
	}

	return fakeForeignSHA
}
