<?php
/**
 * @var Goridge\RelayInterface $relay
 */

use Spiral\Goridge;
use Spiral\RoadRunner;

$rr = new RoadRunner\Worker($relay);

while ($in = $rr->waitPayload()) {
    try {
        fwrite(STDERR, (string) $in->body . "\n");
        $rr->respond(new RoadRunner\Payload("ok"));
    } catch (\Throwable $e) {
        $rr->error((string) $e);
    }
}
