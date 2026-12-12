UPDATE topics SET intro_opens = 'One or two sentences that say what this page covers in this place. The lines before and after it belong to the topic and are the same on every page.' WHERE slug = 'cant-pay-rent';
ALTER TABLE topics DROP COLUMN intro_gives;
