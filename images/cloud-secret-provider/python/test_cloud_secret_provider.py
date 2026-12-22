import os
import unittest
from unittest.mock import patch

from streamnative_cloud_secrets import CloudSecretProvider


class CloudSecretProviderTest(unittest.TestCase):
    def test_literal_and_external_values_can_share_one_provider(self):
        provider = CloudSecretProvider()
        for value in (
            "external:aws:literal",
            'external:aws:{"arn":"a","arn":"b"}',
            'external:azure:{"secretName":"test"}',
            'external:gcp:{"secretResource":"test","field":null}',
        ):
            with patch.dict(os.environ, {"alias": value}), patch.object(provider, "_read") as read:
                self.assertEqual(value, provider.provide_secret("alias", None))
                read.assert_not_called()

        raw = 'external:gcp:{"secretResource":"test","field":"password"}'
        with patch.dict(os.environ, {"alias": raw}), patch.object(
            provider, "_read", return_value='{"password":"resolved"}'
        ) as read:
            self.assertEqual("resolved", provider.provide_secret("alias", None))
            self.assertEqual("resolved", provider.provide_secret("alias", None))
            read.assert_called_once()

    def test_matched_descriptor_fails_closed(self):
        provider = CloudSecretProvider()
        raw = 'external:aws:{"arn":"invalid"}'
        with patch.dict(os.environ, {"alias": raw}):
            with self.assertRaisesRegex(RuntimeError, "^External secret lookup failed for aws$"):
                provider.provide_secret("alias", None)


if __name__ == "__main__":
    unittest.main()
